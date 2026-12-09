package miaoda

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/larkcli"
)

func appListTestClient(t *testing.T, fixtures map[string]AppList) (*Client, string) {
	t.Helper()
	// Unix CLI 替身只在支持 Shell 的测试主机执行。
	if runtime.GOOS == "windows" {
		t.Skip("需要 Unix Shell")
	}
	work := t.TempDir()
	for name, page := range fixtures {
		raw, err := json.Marshal(map[string]any{"data": page})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, name+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	script := `#!/bin/sh
set -eu
ownership= token=first profile= keyword= kind= size=
# 读取参数，确保两个查询沿用同一账号和过滤条件。
while [ "$#" -gt 0 ]; do
  case "$1" in
    --ownership) ownership="$2"; shift ;;
    --page-size) size="$2"; shift ;;
    --page-token=*) token="${1#--page-token=}" ;;
    --profile=*) profile="${1#--profile=}" ;;
    --keyword=*) keyword="${1#--keyword=}" ;;
    --app-type=*) kind="${1#--app-type=}" ;;
  esac
  shift
done
if [ "$profile" != "tenant" ] || [ "$keyword" != "AI 用量" ] ||
   [ "$kind" != "full_stack" ] || [ "$size" != 20 ]; then
  echo 'unexpected query context' >&2
  exit 1
fi
printf '%s:%s\n' "$ownership" "$token" >> "$APP_LIST_REQUESTS"
# 模拟共享查询失败，不能把部分结果当作完整列表。
if [ "${APP_LIST_FAIL_SHARED:-}" = 1 ] && [ "$ownership" = shared ]; then
  printf '{"ok":false,"error":{"type":"api","message":"shared query failed"}}' >&2
  exit 1
fi
cat "$APP_LIST_FIXTURES/$ownership-$token.json"
`
	binary := filepath.Join(work, "lark-cli")
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(work, "requests")
	t.Setenv("MIAODA_LARK_CLI", binary)
	t.Setenv("APP_LIST_FIXTURES", work)
	t.Setenv("APP_LIST_REQUESTS", calls)
	return &Client{Root: work, Lark: larkcli.NewClient(work)}, calls
}

func appPage(ids ...string) AppList {
	page := AppList{Items: []domain.App{}}
	// 测试应用名称与 ID 一致，方便核对合并结果。
	for _, id := range ids {
		page.Items = append(page.Items, domain.App{ID: id, Name: id, Type: "full_stack"})
	}
	return page
}

func TestListAppsCombinesMineAndShared(t *testing.T) {
	client, _ := appListTestClient(t, map[string]AppList{
		"mine-first":   appPage("app_mine", "app_duplicate"),
		"shared-first": appPage("app_duplicate", "app_shared"),
	})
	result, err := client.ListApps(context.Background(), "tenant", "AI 用量", "", "full_stack")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, app := range result.Items {
		ids = append(ids, app.ID)
	}
	if !reflect.DeepEqual(ids, []string{"app_mine", "app_duplicate", "app_shared"}) ||
		result.More || result.NextCursor() != "" {
		t.Fatalf("shared apps missing or duplicated: %+v", result)
	}
}

func TestListAppsMaintainsIndependentPagination(t *testing.T) {
	mineFirst := appPage("app_mine", "app_duplicate")
	mineFirst.More, mineFirst.Next = true, "m2"
	sharedFirst := appPage("app_duplicate", "app_shared")
	sharedFirst.More, sharedFirst.Token = true, "s2"
	sharedSecond := appPage("app_mine", "app_shared_2")
	sharedSecond.More, sharedSecond.Next = true, "s3"
	client, calls := appListTestClient(t, map[string]AppList{
		"mine-first": mineFirst, "mine-m2": appPage("app_shared", "app_mine_2"),
		"shared-first": sharedFirst, "shared-s2": sharedSecond, "shared-s3": appPage("app_shared_3"),
	})
	cursor := ""
	ids := []string{}
	// 连续翻页必须包含两个来源的全部应用，且跨页不重复。
	for page := 0; page < 3; page++ {
		result, err := client.ListApps(context.Background(), "tenant", "AI 用量", cursor, "full_stack")
		if err != nil {
			t.Fatal(err)
		}
		for _, app := range result.Items {
			ids = append(ids, app.ID)
		}
		cursor = result.NextCursor()
		if result.More != (page < 2) {
			t.Fatalf("unexpected pagination state on page %d: %+v", page, result)
		}
	}
	want := []string{"app_mine", "app_duplicate", "app_shared", "app_mine_2", "app_shared_2", "app_shared_3"}
	if !reflect.DeepEqual(ids, want) || cursor != "" {
		t.Fatalf("incomplete or duplicated pages: %v cursor=%q", ids, cursor)
	}
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	// mine 完成后不再重复查询首页或已完成页。
	if lines := strings.Fields(string(raw)); len(lines) != 5 {
		t.Fatalf("completed source fetched again: %s", raw)
	}
}

func TestListAppsDoesNotHideSharedFailure(t *testing.T) {
	client, _ := appListTestClient(t, map[string]AppList{"mine-first": appPage("app_mine")})
	t.Setenv("APP_LIST_FAIL_SHARED", "1")
	result, err := client.ListApps(context.Background(), "tenant", "AI 用量", "", "full_stack")
	if err == nil || !strings.Contains(err.Error(), "shared query failed") || len(result.Items) != 0 {
		t.Fatalf("partial list reported as success: %+v err=%v", result, err)
	}
}

func TestListAppsRejectsInvalidPagination(t *testing.T) {
	first := appPage("app_mine")
	first.More, first.Next = true, "m2"
	client, calls := appListTestClient(t, map[string]AppList{
		"mine-first": first, "shared-first": appPage(),
	})
	result, err := client.ListApps(context.Background(), "tenant", "AI 用量", "", "full_stack")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	// 无效游标、账号或关键词变化均须重新搜索，不能混用分页。
	for _, query := range [][3]string{
		{"tenant", "AI 用量", "invalid"},
		{"another", "AI 用量", result.NextCursor()},
		{"tenant", "changed", result.NextCursor()},
	} {
		if _, err := client.ListApps(context.Background(), query[0], query[1], query[2], "full_stack"); err == nil {
			t.Fatal("invalid pagination accepted")
		}
	}
	after, err := os.ReadFile(calls)
	if err != nil || string(after) != string(before) {
		t.Fatal("invalid pagination issued CLI requests")
	}
}

func TestListAppsRejectsMissingNextToken(t *testing.T) {
	page := appPage("app_mine")
	page.More = true
	client, _ := appListTestClient(t, map[string]AppList{
		"mine-first": page, "shared-first": appPage(),
	})
	if _, err := client.ListApps(context.Background(), "tenant", "AI 用量", "", "full_stack"); err == nil {
		t.Fatal("missing pagination token accepted")
	}
}
