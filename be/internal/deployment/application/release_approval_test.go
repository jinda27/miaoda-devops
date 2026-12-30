package application

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"app-deployment-platform/internal/deployment/domain"
)

// 从发布断点回放真实任务执行器，记录每一次创建和查询。
func TestReleaseApprovalHandoff(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("需要 Unix Shell 替身")
	}
	const reason = "申请将「AI 额度治理」的安装包版本发布到生产环境，用于启用新应用。"
	const missing = `{"error":{"type":"api","code":400000079,"message":"缺少必填参数applyReason"}}`
	const denied = `{"error":{"type":"api","code":403,"message":"没有权限"}}`
	const done = `{"release":{"status":"finished","online_url":"https://example.com/live"},"current_node_info":{"current_status":"PENDING"}}`
	const pending = `{"release":{"status":"publishing","online_url":"https://example.com/early"},"current_node_info":{"currentStatus":"PENDING","result":{"approvalURL":"https://example.com/approval"}}}`
	for _, tc := range []struct {
		name, kind, draft                     string
		manual                                bool
		reject, response, status, calls, sent string
	}{
		{"明确需要审批", "full_stack", "申请更新额度治理工作台。", true, "", "", domain.JobReleaseSubmitted, "create:申请更新额度治理工作台。\n", "申请更新额度治理工作台。"},
		{"无需理由直接上线", "frontend", "不能发送", false, "", done, domain.JobSuccess, "create:\nget\n", ""},
		{"缺理由并进入审批", "full_stack", "", false, missing, pending, domain.JobReleaseSubmitted, "create:\ncreate:" + reason + "\nget\n", reason},
		{"只需理由无需审批", "frontend", "", false, missing, done, domain.JobSuccess, "create:\ncreate:" + reason + "\nget\n", reason},
		{"无理由仍进入审批", "full_stack", "", false, "", pending, domain.JobReleaseSubmitted, "create:\nget\n", ""},
		{"创意应用不传理由", "html", "", false, "", done, domain.JobSuccess, "create:\nget\n", ""},
		{"权限错误不补交", "full_stack", "", false, denied, "", domain.JobFailed, "create:\n", ""},
		{"创意应用不因报错补理由", "html", "", false, missing, "", domain.JobFailed, "create:\n", ""},
		{"无节点不误判审批", "frontend", "", false, "", `{"status":"pending"}`, domain.JobAwaitingResult, "create:\nget\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, "cli")
			script := `#!/bin/sh
set -eu
case "$1:$2" in
  profile:list) printf '[{"name":"tenant","user":"test","tokenStatus":"valid"}]' ;;
  apps:+release-create)
    reason=''; while [ "$#" -gt 0 ]; do
      if [ "$1" = '--apply-reason' ]; then shift; reason=$1; fi
      shift
    done
    printf 'create:%s\n' "$reason" >> calls
    if [ -s reject ] && [ -z "$reason" ]; then cat reject; exit 1; fi
    printf '{"data":{"release_id":"7712345678901234567"}}' ;;
  api:GET)
    test "$3" = /open-apis/spark/v1/apps/app_test/releases/7712345678901234567
    printf 'get\n' >> calls
    printf '{"data":%s}' "$(cat response)" ;;
  *) exit 1 ;;
esac`
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MIAODA_LARK_CLI", bin)
			s, err := NewService(root)
			if err != nil {
				t.Fatal(err)
			}
			job := domain.Job{ID: "0123456789abcdef0123456789abcdef", Profile: "tenant", Kind: "deploy",
				TargetID: "app_test", Source: domain.App{Type: tc.kind}, Name: "AI 额度治理", ApplyReason: tc.draft,
				ApprovalRequired: tc.manual, Status: domain.JobQueued, ResumeFrom: "发布上线", Steps: domain.NewSteps("发布上线")}
			dir := s.Jobs.JobDir(job.ID)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			for file, value := range map[string]string{"reject": tc.reject, "response": tc.response} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			s.runJob(job)
			got, err := s.Jobs.Get(job.ID, job.Profile)
			calls, readErr := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil || readErr != nil || got.Status != tc.status || string(calls) != tc.calls || got.SubmittedReason != tc.sent {
				t.Fatalf("状态=%s 理由=%q 请求=%q 错误=%v/%v", got.Status, got.SubmittedReason, calls, err, readErr)
			}
			// 结束交接后释放目标，禁止查询按钮或重试入口重新启动任务。
			if tc.status == domain.JobReleaseSubmitted {
				if got.HoldsTarget() || got.FinishedAt == nil || got.Failure != nil || got.OnlineURL != "" ||
					got.ReleaseID != "7712345678901234567" || got.Steps[0].Status != domain.StepReleaseSubmitted ||
					!strings.Contains(got.Message, "本次部署已结束") {
					t.Fatalf("审批交接未正确结束：%+v", got)
				}
				if _, code, _ := s.RetryDeploy(context.Background(), job.ID, job.Profile); code != 409 {
					t.Fatalf("允许重新启动已结束的审批任务：%d", code)
				}
				if tc.response == pending && got.ApprovalURL != "https://example.com/approval" {
					t.Fatalf("未保留审批入口：%q", got.ApprovalURL)
				}
			}
		})
	}
}

func TestLegacyApprovalEndsAtLastUpdate(t *testing.T) {
	root := t.TempDir()
	s, err := NewService(root)
	if err != nil {
		t.Fatal(err)
	}
	j := domain.Job{ID: "0123456789abcdef0123456789abcdef", Kind: "deploy", Profile: "tenant", Status: "awaiting_approval",
		ReleaseID: "7712345678901234567", Steps: domain.NewSteps("发布上线")}
	j.Steps[0].Status = j.Status
	if err := os.Mkdir(s.Jobs.JobDir(j.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Jobs.Save(&j); err != nil {
		t.Fatal(err)
	}
	// 服务再次启动时应在本地结单，不访问妙搭或累计停机时间。
	if _, err := NewService(root); err != nil {
		t.Fatal(err)
	}
	got, err := s.Jobs.Get(j.ID, j.Profile)
	if err != nil || got.Status != domain.JobReleaseSubmitted || got.ReleaseID != j.ReleaseID ||
		got.FinishedAt == nil || got.FinishedAt.Sub(j.UpdatedAt) != 0*time.Second {
		t.Fatalf("旧任务未正确结单：%+v %v", got, err)
	}
}
