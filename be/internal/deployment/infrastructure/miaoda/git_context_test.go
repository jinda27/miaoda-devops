package miaoda

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gitinfra "app-deployment-platform/internal/deployment/infrastructure/git"
	"app-deployment-platform/internal/deployment/infrastructure/larkcli"
)

func TestGitHelperUsesSelectedProfileForCloneAndPush(t *testing.T) {
	bin := t.TempDir()
	cli := filepath.Join(bin, "lark-cli")
	script := `#!/bin/sh
profile=default
for arg in "$@"; do
  case "$arg" in --profile=*) profile="${arg#--profile=}" ;; esac
done
if [ "$profile" != "$EXPECTED_PROFILE" ]; then
  printf '%s\n' 'current login does not match initialized credential' >&2
  exit 1
fi
if [ "${LARKSUITE_CLI_USER_ACCESS_TOKEN:-}" != "" ]; then exit 2; fi
printf '%s' "$profile"
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	// 模拟 Git 子进程按 URL 配置调用无 profile 参数的凭据助手。
	gitScript := "#!/bin/sh\nexec lark-cli apps git-credential-helper --app-id app_test get\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(gitScript), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIAODA_LARK_CLI", cli)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LARKSUITE_CLI_USER_ACCESS_TOKEN", "external-credential")
	profile := "CSM测试 'quoted' $literal"
	t.Setenv("EXPECTED_PROFILE", profile)
	client := &Client{Lark: larkcli.NewClient(t.TempDir()), Git: gitinfra.NewRepository()}
	// 未修复时凭据助手落到默认账号，复现截图中的错误。
	_, err := client.Git.Command(context.Background(), t.TempDir(), "clone")
	if err == nil || !strings.Contains(err.Error(), "current login does not match") {
		t.Fatal("test did not reproduce default-profile mismatch")
	}
	ctx, err := client.gitContext(context.Background(), profile, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// 绑定环境后拉取和推送应使用同一账号，并过滤外部凭据。
	for _, operation := range []string{"clone", "push"} {
		output, err := client.Git.Command(ctx, t.TempDir(), operation)
		if err != nil || output != profile {
			t.Fatalf("%s used incorrect profile: output=%q err=%v", operation, output, err)
		}
	}
}

func TestGitContextRejectsMissingProfile(t *testing.T) {
	client := &Client{Lark: larkcli.NewClient(t.TempDir())}
	if _, err := client.gitContext(context.Background(), "", t.TempDir()); err == nil {
		t.Fatal("Git should not fall back to a default profile")
	}
}
