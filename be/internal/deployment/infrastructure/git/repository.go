package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"app-deployment-platform/internal/diagnostics"
)

type Repository struct{}

type environmentKey struct{}

func WithEnvironment(ctx context.Context, env []string) context.Context {
	return context.WithValue(ctx, environmentKey{}, append([]string(nil), env...))
}

var (
	gitANSI          = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	gitURLCredential = regexp.MustCompile(`(?i)(https?://)[^/\s:@]+:[^@\s/]+@`)
	gitBearerSecret  = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+\S+`)
	gitNamedSecret   = regexp.MustCompile(`(?i)\b(token|secret|password|api[_-]?key)(\s*[:=]\s*)([^\s&]+)`)
	gitQuerySecret   = regexp.MustCompile(`(?i)([?&](?:access_token|token|secret|password|api[_-]?key)=)[^&\s]+`)
)

const maxGitErrorRunes = 1200

func NewRepository() *Repository {
	return &Repository{}
}

func (r *Repository) Command(ctx context.Context, dir string, args ...string) (string, error) {
	started := time.Now()
	operation := gitOperation(args)
	diagnostics.Record(ctx, "info", "Git %s 开始；工作目录 %s", operation, dir)
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	env := os.Environ()
	// 任务专属环境让凭据助手使用所选账号。
	if scoped, ok := ctx.Value(environmentKey{}).([]string); ok {
		env = scoped
	}
	cmd.Env = append(append([]string(nil), env...), "GIT_TERMINAL_PROMPT=0")
	cmd.Dir, cmd.WaitDelay = dir, 5*time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		diagnostics.Output(ctx, "Git 错误输出", stderr.Bytes())
		diagnostics.Output(ctx, "Git 标准输出", stdout.Bytes())
		detail := sanitizeGitError(stderr.String())
		// Git 未输出 stderr 时保留进程错误。
		if detail == "" {
			detail = sanitizeGitError(err.Error())
		}
		log.Printf("[git] finished operation=%s status=failed duration_ms=%d detail=%q",
			operation, time.Since(started).Milliseconds(), detail)
		diagnostics.Record(ctx, "error", "Git %s 失败；耗时 %d ms；%v",
			operation, time.Since(started).Milliseconds(), err)
		return "", fmt.Errorf("Git %s 失败：%s", operation, detail)
	}
	diagnostics.Record(ctx, "info", "Git %s 完成；耗时 %d ms；输出 %d 字节",
		operation, time.Since(started).Milliseconds(), stdout.Len())
	log.Printf("[git] finished operation=%s status=success duration_ms=%d output_bytes=%d",
		operation, time.Since(started).Milliseconds(), stdout.Len())
	return stdout.String(), nil
}

func gitOperation(args []string) string {
	// 跳过 git -c key=value，定位真实子命令。
	for index := 0; index < len(args); index++ {
		if args[index] == "-c" {
			index++
			continue
		}
		if !strings.HasPrefix(args[index], "-") {
			return args[index]
		}
	}
	return "操作"
}

func sanitizeGitError(value string) string {
	value = diagnostics.Sanitize(value)
	value = gitANSI.ReplaceAllString(value, "")
	value = gitURLCredential.ReplaceAllString(value, "${1}[凭据已脱敏]@")
	value = gitBearerSecret.ReplaceAllString(value, "$1 [已脱敏]")
	value = gitNamedSecret.ReplaceAllString(value, "$1$2[已脱敏]")
	value = gitQuerySecret.ReplaceAllString(value, "$1[已脱敏]")
	lines := make([]string, 0, 4)
	// 合并 stderr 多行，避免页面错误区破坏布局。
	for _, line := range strings.Split(strings.ReplaceAll(value, "\r", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	detail := strings.Join(lines, "；")
	runes := []rune(detail)
	if len(runes) > maxGitErrorRunes {
		detail = string(runes[:maxGitErrorRunes]) + "…"
	}
	return detail
}

func preservePath(relative string) bool {
	root, _, _ := strings.Cut(filepath.ToSlash(relative), "/")
	root = strings.ToLower(root)
	return root == ".git" || root == ".spark" || root == ".spark_project" ||
		root == ".agents" || root == ".claude" || strings.HasPrefix(root, ".env")
}

func (r *Repository) ReplaceSource(ctx context.Context, source, target string) error {
	started := time.Now()
	tracked, err := r.Command(ctx, target, "ls-files", "-z")
	if err != nil {
		return err
	}
	// 删除目标仓库中可覆盖的已跟踪文件。
	for _, relative := range strings.Split(tracked, "\x00") {
		if relative == "" || preservePath(relative) {
			continue
		}
		if err := os.Remove(filepath.Join(target, relative)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return errors.New("无法清理目标项目模板文件")
		}
	}
	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil || relative == "." {
			return err
		}
		if preservePath(relative) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		output := filepath.Join(target, relative)
		if entry.IsDir() {
			return os.MkdirAll(output, 0700)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return os.WriteFile(output, raw, info.Mode().Perm())
	})
	if err != nil {
		log.Printf("[git] replace_source status=failed duration_ms=%d error=%q", time.Since(started).Milliseconds(), err)
		return err
	}
	log.Printf("[git] replace_source status=success duration_ms=%d source=%q target=%q",
		time.Since(started).Milliseconds(), source, target)
	return nil
}
