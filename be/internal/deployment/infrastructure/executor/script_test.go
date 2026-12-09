package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"app-deployment-platform/internal/deployment/domain"
)

func TestRunCapturesFailureDetails(t *testing.T) {
	script := "printf '%s\\n' '==> [执行 DDL] 开始' '  -> FAIL(rc=1)：SQLSTATE 42703' '!! [执行 DDL] 失败，DDL 执行失败'; exit 1"
	err := NewRunner().Run(context.Background(), t.TempDir(), os.Environ(), func(string) {}, "sh", "-c", script)

	var failure *ScriptFailure
	if !errors.As(err, &failure) {
		t.Fatalf("expected ScriptFailure, got %T", err)
	}
	if failure.Step != "执行 DDL" || failure.Reason != "DDL 执行失败" {
		t.Fatalf("unexpected failure: %#v", failure)
	}
	if !strings.Contains(strings.Join(failure.Details, "\n"), "SQLSTATE 42703") {
		t.Fatalf("missing technical details: %#v", failure.Details)
	}

	job := domain.Job{
		Status: domain.JobRunning,
		Steps:  []domain.Step{{Key: "执行 DDL", Label: "执行 DDL", Status: domain.StepRunning}},
	}
	job.Finish(fmt.Errorf("部署中止：%w", err))
	if job.Failure == nil || job.Failure.Step != "执行 DDL" || len(job.Failure.Details) == 0 {
		t.Fatalf("structured failure was not saved: %#v", job.Failure)
	}
}

func TestRunCapturesTableFailureWithoutLeakingSecrets(t *testing.T) {
	script := "printf '%s\\n' '== Step 3/5 生成 docs/agent_assemble 产物 ==' '表结构查询失败：ai_case（3 次尝试）：HTTP 503 token=private Bearer credential' '并行查询表结构失败（部分表 detail 未取到）' '✗ 生成拆分 DDL 失败'; exit 1"
	err := NewRunner().Run(context.Background(), t.TempDir(), os.Environ(), func(string) {}, "sh", "-c", script)
	var failure *ScriptFailure
	if !errors.As(err, &failure) || failure.Step != "导出部署配置" {
		t.Fatalf("unexpected failure: %#v", err)
	}
	if !strings.Contains(failure.Reason, "ai_case") || !strings.Contains(failure.Reason, "HTTP 503") {
		t.Fatalf("missing table failure: %#v", failure)
	}
	// 失败摘要和详情均不能包含凭据。
	for _, secret := range []string{"private", "credential"} {
		if strings.Contains(failure.Reason+strings.Join(failure.Details, "\n"), secret) {
			t.Fatalf("failure contains secret: %#v", failure)
		}
	}
}

func TestRunCapturesFinalLineWithoutNewline(t *testing.T) {
	err := NewRunner().Run(context.Background(), t.TempDir(), os.Environ(), func(string) {},
		"sh", "-c", "printf 'fatal: signing failed password=hidden'; exit 1")
	var failure *ScriptFailure
	if !errors.As(err, &failure) || !strings.Contains(strings.Join(failure.Details, "\n"), "signing failed") {
		t.Fatalf("final output was discarded: %v", err)
	}
	if strings.Contains(strings.Join(failure.Details, "\n"), "hidden") {
		t.Fatal("final output exposed a secret")
	}
}
