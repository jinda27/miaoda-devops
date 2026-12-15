package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"app-deployment-platform/internal/deployment/application"
	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/larkcli"
	httpapi "app-deployment-platform/internal/deployment/interfaces/http"
	environment "app-deployment-platform/internal/environment/application"
	"app-deployment-platform/internal/environment/infrastructure"
	"app-deployment-platform/internal/startup"
)

func main() {
	larkcli.ClearInheritedCredentials()
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	projectDir, err := projectDirectory()
	if err != nil {
		log.Fatal(err)
	}
	logDir := filepath.Join(projectDir, "logs")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		log.Fatalf("创建日志目录失败：%v", err)
	}
	logFile, err := os.OpenFile(filepath.Join(logDir, "server.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		log.Fatalf("打开服务日志失败：%v", err)
	}
	defer logFile.Close()
	log.SetOutput(io.MultiWriter(logFile, os.Stderr))

	port := os.Getenv("PORT")
	if port == "" {
		port = "18080"
	}
	address := net.JoinHostPort("127.0.0.1", port)
	listener, err := net.Listen("tcp", address)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()

	tools, err := infrastructure.Configure(projectDir, os.Getenv("MIAODA_PACKAGES_DIR"))
	if err != nil {
		log.Fatal(err)
	}
	service, err := application.NewService(filepath.Join(projectDir, "data"))
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	environmentService := environment.NewService(tools)
	httpapi.RegisterRoutes(mux, service, environmentService, startup.Identity(projectDir))
	shutdown := make(chan struct{}, 1)
	httpapi.RegisterShutdownRoute(mux, func() error {
		jobs, err := service.Jobs.List()
		if err != nil {
			return errors.New("无法检查任务状态，请稍后重试")
		}
		// 任一账号的任务仍在运行时保留服务。
		for _, job := range jobs {
			if job.Status == domain.JobQueued || job.Status == domain.JobRunning {
				return errors.New("有打包或部署任务正在执行，请等待任务完成后关闭服务")
			}
		}
		if job := environmentService.Installation(); job != nil && job.Status == "running" {
			return errors.New("环境正在安装，请等待安装完成后关闭服务")
		}
		return nil
	}, func() { shutdown <- struct{}{} })
	webDir := os.Getenv("MIAODA_WEB_DIR")
	if webDir == "" {
		webDir = filepath.Join(projectDir, "fe", "dist")
	}
	mux.Handle("GET /", http.FileServer(http.Dir(webDir)))

	requestContext, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	server := &http.Server{
		Addr:              listener.Addr().String(),
		Handler:           httpapi.LocalOnly(mux),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return requestContext },
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		fromPage := false
		// 页面关闭和系统退出信号共用清理流程。
		select {
		case <-shutdown:
			fromPage = true
		case <-signals:
		}
		log.Printf("[service] stopping")
		cancelRequests()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("[service] shutdown_failed error=%q", err)
			_ = server.Close()
		}
		service.Auth.Shutdown(ctx)
		service.Config.Shutdown(ctx)
		// 通知源码监听器停止前端，桌面包仅退出当前服务。
		if marker := os.Getenv("MIAODA_DEV_SHUTDOWN_FILE"); fromPage && marker != "" {
			if err := os.WriteFile(marker, []byte("stopped\n"), 0600); err != nil {
				log.Printf("[service] shutdown_marker_failed error=%q", err)
			}
		}
		log.Printf("[service] stopped")
	}()
	log.Printf("[service] started address=http://%s", server.Addr)
	mode := os.Getenv("MIAODA_DESKTOP_STARTUP")
	// Windows 支持动态端口，Mac 启动器继续接收原有的就绪信号。
	if mode == "1" || mode == "2" {
		signal := "ready"
		if mode == "2" {
			signal = fmt.Sprintf("ready %d", listener.Addr().(*net.TCPAddr).Port)
		}
		if _, err := fmt.Fprintln(os.Stdout, signal); err != nil {
			log.Fatalf("无法通知桌面启动器：%v", err)
		}
		log.SetOutput(logFile)
	}
	// 正常关闭等待清理完成，再以成功状态退出。
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-stopped
}

func projectDirectory() (string, error) {
	// 桌面程序显式指定数据目录，源码启动继续沿用项目目录。
	if root := os.Getenv("MIAODA_PROJECT_DIR"); root != "" {
		return filepath.Abs(root)
	}
	current, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if filepath.Base(current) == "be" {
		return filepath.Abs("..")
	}
	return current, nil
}
