package miaoda

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/persistence"
)

// 验证延迟地址、临时错误和非终态地址的处理。
func TestWaitForReleaseURL(t *testing.T) {
	const address = "https://example.feishuapp.com/app/app_test"
	responses := []releaseStatus{
		{Status: "finished"},
		{Status: "finished", URL: address},
		{Status: "publishing", URL: address},
		{Status: "finished", URL: "http://example.com"},
		{Status: "finished", URL: address},
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	calls := 0
	got := waitForReleaseURL(ctx, time.Millisecond, func(context.Context) (releaseStatus, error) {
		index := calls
		calls++
		// 临时接口失败不得结束补查。
		if index == 1 {
			return responses[index], errors.New("temporary failure")
		}
		return responses[index], nil
	})
	if got != address || calls != len(responses) {
		t.Fatalf("补查结果错误：url=%q calls=%d", got, calls)
	}
}

// 验证补查有截止时间，已取消时不会继续请求。
func TestWaitForReleaseURLStops(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	calls := 0
	query := func(context.Context) (releaseStatus, error) {
		calls++
		return releaseStatus{Status: "finished"}, nil
	}
	if got := waitForReleaseURL(ctx, time.Millisecond, query); got != "" || calls == 0 {
		t.Fatalf("超时补查结果错误：url=%q calls=%d", got, calls)
	}
	previous := calls
	if got := waitForReleaseURL(ctx, time.Millisecond, query); got != "" || calls != previous {
		t.Fatalf("取消后仍在请求：url=%q calls=%d", got, calls)
	}
}

// 验证两种部署流程保存延迟地址，补查失败仍保留发布成功。
func TestPublishedReleaseURL(t *testing.T) {
	const address = "https://example.feishuapp.com/app/app_test"
	flows := []string{"full_stack", "frontend"}
	cases := []struct {
		name      string
		initial   string
		later     string
		wrapped   bool
		queryFail bool
	}{
		{name: "直接返回地址", initial: address, later: address},
		{name: "延迟返回地址", later: address, wrapped: true},
		{name: "始终无地址", wrapped: true},
		{name: "补查接口失败", queryFail: true},
	}
	for _, flow := range flows {
		for _, tc := range cases {
			t.Run(flow+"/"+tc.name, func(t *testing.T) {
				client, work := newDDLTestClient(t, `
# 仅允许查询同一次发布，禁止创建新发布。
case "$1:$2" in
  api:GET) test "$3" = /open-apis/spark/v1/apps/app_test/releases/release_test ;;
  apps:+release-get) ;;
  *) exit 1 ;;
esac
profile_ok=false
for arg in "$@"; do
  case "$arg" in --profile=tenant) profile_ok=true ;; esac
done
$profile_ok
count=0
if [ -f requests ]; then count="$(cat requests)"; fi
count=$((count + 1))
printf '%s' "$count" > requests
if [ "$count" -eq 1 ]; then
  printf '%s' "$RELEASE_TEST_INITIAL"
elif [ "$RELEASE_TEST_FAIL" = true ]; then
  printf '{"ok":false,"error":{"code":503,"message":"temporary failure"}}'
  exit 1
else
  printf '%s' "$RELEASE_TEST_LATER"
fi
`)
				response := func(value string) string {
					payload := map[string]any{"status": "finished", "online_url": value}
					// 覆盖发布详情的平铺和 release 包装两种响应。
					if tc.wrapped {
						payload = map[string]any{"release": payload}
					}
					raw, err := json.Marshal(map[string]any{"ok": true, "data": payload})
					if err != nil {
						t.Fatal(err)
					}
					return string(raw)
				}
				t.Setenv("RELEASE_TEST_INITIAL", response(tc.initial))
				t.Setenv("RELEASE_TEST_LATER", response(tc.later))
				failure := "false"
				if tc.queryFail {
					failure = "true"
				}
				t.Setenv("RELEASE_TEST_FAIL", failure)
				repository, err := persistence.NewFileJobRepository(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				client.Jobs = repository
				job := domain.Job{ID: "0123456789abcdef0123456789abcdef", Kind: "deploy",
					Profile: "tenant", TargetID: "app_test", ReleaseID: "release_test", Status: domain.JobRunning,
					Steps: domain.NewSteps("创建/复用应用", "提交并推送代码", "发布上线")}
				if err := os.Mkdir(repository.JobDir(job.ID), 0700); err != nil {
					t.Fatal(err)
				}
				// 为 macOS 首次启动脚本预留时间，空地址场景仍在下次轮询前截止。
				timeout := 3 * time.Second
				if tc.later == "" || tc.queryFail {
					timeout = 1500 * time.Millisecond
				}
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				defer cancel()
				// 从已有发布继续，避免执行部署写操作。
				if flow == "full_stack" {
					err = client.releaseFullStack(ctx, &job, work)
				} else {
					err = client.DeploySource(ctx, &job, work, "")
				}
				if err != nil {
					t.Fatal(err)
				}
				job.Finish(nil)
				expected := tc.later
				if tc.queryFail {
					expected = ""
				}
				step := job.Steps[len(job.Steps)-1]
				if job.Status != domain.JobSuccess || step.Status != domain.StepSuccess ||
					job.ReleaseID != "release_test" || job.OnlineURL != expected {
					t.Fatalf("发布结果错误：status=%s step=%#v url=%q", job.Status, step, job.OnlineURL)
				}
				if expected == "" && !strings.Contains(step.Detail, "无需重新部署") {
					t.Fatalf("缺少无地址提示：%s", step.Detail)
				}
				saved, err := repository.Get(job.ID, job.Profile)
				if err != nil || saved.OnlineURL != expected {
					t.Fatalf("地址未保存：url=%q err=%v", saved.OnlineURL, err)
				}
				count, err := os.ReadFile(filepath.Join(work, "requests"))
				expectedCount := "2"
				if tc.initial != "" {
					expectedCount = "1"
				}
				if err != nil || string(count) != expectedCount {
					t.Fatalf("请求次数错误：count=%s err=%v", count, err)
				}
			})
		}
	}
}
