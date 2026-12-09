package larkcli

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProfileListLogging(t *testing.T) {
	client := newProfileTestClient(t, "tenant")
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)

	// 成功的账号状态检查不产生重复日志。
	if _, err := client.Profiles(context.Background()); err != nil {
		t.Fatal(err)
	}
	if output.Len() != 0 {
		t.Fatalf("成功状态检查仍输出日志：%s", output.String())
	}
	// 用户操作仍保留成功结果。
	if status, err := client.RemoveProfile(context.Background(), "tenant"); err != nil || status != 200 {
		t.Fatalf("删除测试账号失败：status=%d err=%v", status, err)
	}
	if !strings.Contains(output.String(), `operation="profile remove"`) {
		t.Fatal("用户操作的结果日志被过滤")
	}
	output.Reset()
	t.Setenv("MOCK_PROFILE_FAIL", "1")
	// 真实的 CLI 读取错误仍输出，便于定位故障。
	if _, err := client.Profiles(context.Background()); err == nil {
		t.Fatal("预期读取失败")
	}
	if !strings.Contains(output.String(), `operation="profile list"`) || !strings.Contains(output.String(), "status=failed") {
		t.Fatalf("账号状态检查的失败日志被过滤：%s", output.String())
	}
}

func newProfileTestClient(t *testing.T, name string) *Client {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("需要 Unix Shell")
	}
	work := t.TempDir()
	binary := filepath.Join(work, "lark-cli")
	script := `#!/bin/sh
set -eu
case "$1 $2" in
  "profile list")
    if [ "${MOCK_PROFILE_FAIL:-}" = 1 ]; then
      printf '{"ok":false,"error":{"message":"无法读取配置"}}'
    elif [ -f .removed ]; then
      printf '[]'
    else
      printf '[{"name":"%s","tokenStatus":"not_logged_in"}]' "$MOCK_PROFILE_NAME"
    fi ;;
  "profile remove")
    printf '%s\n' "$@" > .remove-args
    if [ "${LARKSUITE_CLI_APP_SECRET:-}" != "" ]; then exit 1; fi
    if [ "${MOCK_REMOVE_FAIL:-}" = 1 ]; then
      printf '{"ok":false,"error":{"message":"删除失败"}}'
      exit 0
    fi
    [ "$3" = "--" ] && [ "$4" = "$MOCK_PROFILE_NAME" ]
    : > .removed
    printf '{"ok":true}' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIAODA_LARK_CLI", binary)
	t.Setenv("MOCK_PROFILE_NAME", name)
	return NewClient(work)
}

func TestRemoveProfile(t *testing.T) {
	// 覆盖中文、参数前缀及未登录的最后一个账号。
	for _, name := range []string{"样板间", "--tenant"} {
		t.Run(name, func(t *testing.T) {
			client := newProfileTestClient(t, name)
			t.Setenv("LARKSUITE_CLI_APP_SECRET", "external-test-secret")
			status, err := client.RemoveProfile(context.Background(), name)
			if err != nil || status != 200 {
				t.Fatalf("删除失败：status=%d err=%v", status, err)
			}
			args, err := os.ReadFile(filepath.Join(client.WorkDir(), ".remove-args"))
			if err != nil || string(args) != "profile\nremove\n--\n"+name+"\n" {
				t.Fatalf("删除命令参数错误：%q err=%v", args, err)
			}
			profiles, err := NewClient(client.WorkDir()).Profiles(context.Background())
			if err != nil || len(profiles) != 0 {
				t.Fatalf("重启后仍存在已删除账号：%+v err=%v", profiles, err)
			}
		})
	}
}

func TestRemoveProfileFailures(t *testing.T) {
	tests := []struct {
		name   string
		target string
		env    string
		status int
	}{
		{name: "未指定账号", status: 400},
		{name: "名称超长", target: strings.Repeat("x", 257), status: 400},
		{name: "账号不存在", target: "missing", status: 404},
		{name: "列表读取失败", target: "tenant", env: "MOCK_PROFILE_FAIL", status: 502},
		{name: "CLI结构化失败", target: "tenant", env: "MOCK_REMOVE_FAIL", status: 502},
	}
	// 失败不得误报成功或清除已有账号。
	for _, item := range tests {
		t.Run(item.name, func(t *testing.T) {
			client := newProfileTestClient(t, "tenant")
			if item.env != "" {
				t.Setenv(item.env, "1")
			}
			status, err := client.RemoveProfile(context.Background(), item.target)
			if err == nil || status != item.status {
				t.Fatalf("错误状态：status=%d err=%v", status, err)
			}
			if _, err := os.Stat(filepath.Join(client.WorkDir(), ".removed")); !os.IsNotExist(err) {
				t.Fatal("失败请求删除了账号")
			}
		})
	}
}

func TestRemoveProfileDuringConfigurationOrAuthorization(t *testing.T) {
	// 后端也应阻止二维码任务与删除操作交错。
	for _, operation := range []string{"config", "auth"} {
		t.Run(operation, func(t *testing.T) {
			client := newProfileTestClient(t, "tenant")
			config, auth := NewConfigService(client), NewAuthService(client)
			if operation == "config" {
				config.current = TenantConfiguration{Name: "new", Status: "pending"}
			} else {
				auth.items["tenant"] = Authorization{Status: "pending"}
			}
			status, err := config.RemoveProfile(context.Background(), "tenant", auth)
			if err == nil || status != 409 {
				t.Fatalf("未阻止进行中的任务：status=%d err=%v", status, err)
			}
			if _, err := os.Stat(filepath.Join(client.WorkDir(), ".remove-args")); !os.IsNotExist(err) {
				t.Fatal("仍然执行了删除命令")
			}
		})
	}
}

func TestRemoveProfileClearsStaleTasks(t *testing.T) {
	client := newProfileTestClient(t, "tenant")
	config, auth := NewConfigService(client), NewAuthService(client)
	config.current = TenantConfiguration{ID: "old-config", Name: "tenant", Status: "expired"}
	auth.items["tenant"] = Authorization{ID: "old-auth", Status: "expired"}
	if status, err := config.RemoveProfile(context.Background(), "tenant", auth); err != nil || status != 200 {
		t.Fatalf("删除失败：status=%d err=%v", status, err)
	}
	if config.Current().ID != "" {
		t.Fatal("已删除账号仍展示旧配置二维码")
	}
	if _, err := auth.Status("old-auth", "tenant"); err == nil {
		t.Fatal("已删除账号仍保留旧授权任务")
	}
}
