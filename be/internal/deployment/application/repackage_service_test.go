package application

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/persistence"
)

func TestRepackageCreatesNewFullPackageJob(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "lark-cli")
	script := `#!/bin/sh
if [ "$1" = "profile" ] && [ "$2" = "list" ]; then
  printf '[{"name":"tenant","user":"tester","tokenStatus":"valid"}]'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIAODA_LARK_CLI", binary)
	service, err := NewService(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	previous := domain.Job{
		ID: "0123456789abcdef0123456789abcdef", Kind: "package", Profile: "tenant",
		Name: "测试应用", Source: domain.App{ID: "app_test"}, Status: domain.JobFailed,
		CreatedAt: time.Now(), UpdatedAt: time.Now(), Steps: domain.NewSteps("失败步骤"),
	}
	if err := os.Mkdir(service.Jobs.JobDir(previous.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := persistence.WriteJSON(filepath.Join(service.Jobs.JobDir(previous.ID), "job.json"), &previous); err != nil {
		t.Fatal(err)
	}

	created, status, err := service.Repackage(context.Background(), previous.ID, previous.Profile)
	if err != nil || status != 202 {
		t.Fatalf("重新打包创建失败：status=%d err=%v", status, err)
	}
	if created.ID == previous.ID || created.Kind != "package" || created.Source.ID != previous.Source.ID {
		t.Fatalf("重新打包任务不正确：%#v", created)
	}
	if created.ResumeFrom != "" || created.Status != domain.JobQueued || len(created.Steps) != 5 {
		t.Fatalf("重新打包没有完整重启：%#v", created)
	}

	// 等待后台失败退出，避免测试目录清理时仍有任务写入。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := service.Jobs.Get(created.ID, created.Profile)
		if getErr == nil && current.Status == domain.JobFailed {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("重新打包后台任务未结束")
}

func TestRepackageRejectsNonFailedPackage(t *testing.T) {
	repository, err := persistence.NewFileJobRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job := domain.Job{
		ID: "fedcba9876543210fedcba9876543210", Kind: "package", Profile: "tenant",
		Source: domain.App{ID: "app_test"}, Status: domain.JobSuccess,
	}
	if err := os.Mkdir(repository.JobDir(job.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := persistence.WriteJSON(filepath.Join(repository.JobDir(job.ID), "job.json"), &job); err != nil {
		t.Fatal(err)
	}
	service := Service{Jobs: repository}
	if _, status, err := service.Repackage(context.Background(), job.ID, job.Profile); err == nil || status != 409 {
		t.Fatalf("已成功任务被允许重新打包：status=%d err=%v", status, err)
	}
}
