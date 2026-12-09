package larkcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func packagingSourceRepository(t *testing.T, develop bool) string {
	t.Helper()
	// Unix Shell 测试不在 Windows 主机执行。
	if runtime.GOOS == "windows" {
		t.Skip("需要 Unix Shell")
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "empty-gitconfig"))
	repo := filepath.Join(t.TempDir(), "source with spaces")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		// 使用测试作者创建本地提交，禁止读取个人 Git 配置。
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("prepare repository: %v\n%s", err, output)
		}
	}
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	run("init", "-b", "main")
	marker := filepath.Join(repo, "source.txt")
	if err := os.WriteFile(marker, []byte("published"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "source.txt")
	run("commit", "-m", "published source")
	// 开发提交故意与默认发布分支不同。
	if develop {
		run("checkout", "-b", "sprint/default")
		if err := os.WriteFile(marker, []byte("unpublished development"), 0600); err != nil {
			t.Fatal(err)
		}
		run("commit", "-am", "development source")
		run("checkout", "main")
	}
	return repo
}

func TestPackagingClonesDevelopmentInsteadOfDefaultBranch(t *testing.T) {
	repo := packagingSourceRepository(t, true)
	client := newAuthorizationTestClient(t)
	// 旧组件省略分支和 CLI 回退显式指定分支都应得到开发代码。
	for _, mode := range []string{"legacy-exporter", "cli-init"} {
		t.Run(mode, func(t *testing.T) {
			work := t.TempDir()
			env, err := client.PackagingEnvironment(work, "tenant", "sprint/default")
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(work, "cloned source")
			args := []string{"git", "clone", "--depth", "1"}
			// 模拟 CLI 初始化明确传入开发分支。
			if mode == "cli-init" {
				args = append(args, "--branch", "sprint/default")
			}
			args = append(args, "--", repo, target)
			cmd := exec.Command("bash", append([]string{"-c", `exec "$@"`, "package"}, args...)...)
			cmd.Env = env
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("clone failed: %v\n%s", err, output)
			}
			source, err := os.ReadFile(filepath.Join(target, "source.txt"))
			if err != nil || string(source) != "unpublished development" {
				t.Fatalf("packaging used published source: %q %v", source, err)
			}
		})
	}
}

func TestPackagingDoesNotFallBackToPublishedSource(t *testing.T) {
	repo := packagingSourceRepository(t, false)
	client := newAuthorizationTestClient(t)
	// 缺少开发分支和旧组件要求 main 都不能产出发布代码。
	for _, branch := range []string{"", "--branch=main", "-bmain", "--branch main"} {
		t.Run(branch, func(t *testing.T) {
			work := t.TempDir()
			env, err := client.PackagingEnvironment(work, "tenant", "sprint/default")
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(work, "clone")
			args := append([]string{"git", "clone"}, strings.Fields(branch)...)
			args = append(args, "--", repo, target)
			cmd := exec.Command("bash", append([]string{"-c", `exec "$@"`, "package"}, args...)...)
			cmd.Env = env
			if output, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("packaging unexpectedly accepted published source: %s", output)
			}
			if _, err := os.Stat(filepath.Join(target, "source.txt")); !os.IsNotExist(err) {
				t.Fatal("failed packaging left published source")
			}
		})
	}
}
