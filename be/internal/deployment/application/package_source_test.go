package application

import (
	"archive/zip"
	"context"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"app-deployment-platform/internal/deployment/domain"
)

func TestExportDevelopmentSource(t *testing.T) {
	// CLI 本地替身需要 Unix Shell。
	if runtime.GOOS == "windows" {
		t.Skip("需要 Unix Shell")
	}
	for _, kind := range []string{"frontend", "html", "missing-branch"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			repo := filepath.Join(root, "source with spaces")
			if err := os.Mkdir(repo, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
			run := func(dir string, args ...string) {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...)
				cmd.Dir = dir
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("fixture git failed: %v\n%s", err, output)
				}
			}
			run(repo, "init", "-b", "main")
			sourceName := "index.html"
			source := "published"
			if err := os.WriteFile(filepath.Join(repo, sourceName), []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, "package.json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			run(repo, "add", ".")
			run(repo, "commit", "-m", "published code")
			// 模拟尚未发布的开发代码，保持默认分支为 main。
			if kind != "missing-branch" {
				run(repo, "checkout", "-b", "sprint/default")
				if err := os.WriteFile(filepath.Join(repo, sourceName), []byte("unpublished development"), 0600); err != nil {
					t.Fatal(err)
				}
				run(repo, "commit", "-am", "development code")
				run(repo, "checkout", "main")
			}
			localURL := (&url.URL{Scheme: "file", Path: repo}).String()
			run(root, "config", "--global", "url."+localURL+".insteadOf", "https://packaging.invalid/source.git")
			cli := filepath.Join(root, "lark-cli")
			script := `#!/bin/sh
printf '{"data":{"repository_url":"https://packaging.invalid/source.git"}}'
`
			if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MIAODA_LARK_CLI", cli)
			service, err := NewService(filepath.Join(root, "data"))
			if err != nil {
				t.Fatal(err)
			}
			work := t.TempDir()
			output := filepath.Join(work, "source.zip")
			err = service.exportDevelopmentSource(context.Background(), work, "tenant", "app_test", output)
			// 无开发分支时不得产出发布代码安装包。
			if kind == "missing-branch" {
				if err == nil {
					t.Fatal("missing development branch was accepted")
				}
				if _, statErr := os.Stat(output); !os.IsNotExist(statErr) {
					t.Fatal("failed export produced an archive")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			archive, err := zip.OpenReader(output)
			if err != nil {
				t.Fatal(err)
			}
			defer archive.Close()
			entry, err := archive.Open(sourceName)
			if err != nil {
				t.Fatal(err)
			}
			defer entry.Close()
			code, err := io.ReadAll(entry)
			if err != nil || string(code) != "unpublished development" {
				t.Fatalf("archive used published code: %q %v", code, err)
			}
			// 真实源码归档必须能转换为平台可导入的安装包。
			final := filepath.Join(work, "package.zip")
			if err := service.Archive.Create(output, final, domain.App{ID: "app_test", Name: "test", Type: kind}); err != nil {
				t.Fatal(err)
			}
			if _, err := service.Archive.Inspect(final); err != nil {
				t.Fatal(err)
			}
			for _, file := range archive.File {
				if strings.HasPrefix(file.Name, ".git/") {
					t.Fatal("archive includes Git internal files")
				}
			}
		})
	}
}
