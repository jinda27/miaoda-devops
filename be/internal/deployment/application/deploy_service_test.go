package application

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/persistence"
)

func TestPackageHistoryKeepsLatestJobPerApp(t *testing.T) {
	repository, err := persistence.NewFileJobRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	jobs := []domain.Job{
		{Kind: "package", Profile: "tenant", Source: domain.App{ID: "app_a"}, Status: domain.JobSuccess},
		{Kind: "package", Profile: "tenant", Source: domain.App{ID: "app_b"}, Status: domain.JobSuccess},
		{Kind: "package", Profile: "tenant", Source: domain.App{ID: "app_a"}, Status: domain.JobFailed},
		{Kind: "package", Profile: "other", Source: domain.App{ID: "app_a"}, Status: domain.JobSuccess},
		{Kind: "deploy", Profile: "tenant", Source: domain.App{ID: "app_a"}, Status: domain.JobSuccess},
		{Kind: "deploy", Profile: "tenant", Source: domain.App{ID: "app_a"}, Status: domain.JobSuccess},
		{Kind: "package", Profile: "tenant", Status: domain.JobSuccess},
		{Kind: "package", Profile: "tenant", Status: domain.JobFailed},
		{Kind: "package", Profile: "tenant", Source: domain.App{ID: "app_c"}, Status: domain.JobQueued},
		{Kind: "package", Profile: "tenant", Source: domain.App{ID: "app_c"}, Status: domain.JobRunning},
	}
	// 同名应用按 ID 区分，旧记录更新不能覆盖后创建的任务。
	for i := range jobs {
		jobs[i].ID = fmt.Sprintf("%032x", i+1)
		jobs[i].Name = "同名应用"
		jobs[i].CreatedAt = base.Add(time.Duration(i) * time.Minute)
		jobs[i].UpdatedAt = base.Add(time.Duration(len(jobs)-i) * time.Hour)
		if err := os.Mkdir(repository.JobDir(jobs[i].ID), 0700); err != nil {
			t.Fatal(err)
		}
		if err := persistence.WriteJSON(filepath.Join(repository.JobDir(jobs[i].ID), "job.json"), &jobs[i]); err != nil {
			t.Fatal(err)
		}
	}
	service := Service{Jobs: repository}
	cases := []struct {
		kind, profile string
		indices       []int
	}{
		{"package", "tenant", []int{9, 7, 6, 2, 1}},
		{"deploy", "tenant", []int{5, 4}},
		{"package", "other", []int{3}},
		{"package", "", nil},
	}
	// 校验最新状态、倒序、账号隔离和部署记录保留。
	for _, tc := range cases {
		t.Run(tc.kind+"/"+tc.profile, func(t *testing.T) {
			items, err := service.ListJobs(tc.kind, tc.profile)
			if err != nil || len(items) != len(tc.indices) {
				t.Fatalf("list: count=%d want=%d err=%v", len(items), len(tc.indices), err)
			}
			// 每个位置必须返回预期任务及其最新状态。
			for i, index := range tc.indices {
				if items[i].ID != jobs[index].ID || items[i].Status != jobs[index].Status {
					t.Fatalf("item %d: got=%s/%s want=%s/%s", i, items[i].ID, items[i].Status, jobs[index].ID, jobs[index].Status)
				}
			}
		})
	}
	// 去重只影响列表，旧任务仍可读取详情和安装包。
	if _, err := service.GetJob(jobs[0].ID, jobs[0].Profile); err != nil {
		t.Fatalf("old job lost: %v", err)
	}
}

func TestDeploymentHistoryPrunedOnStartup(t *testing.T) {
	root := t.TempDir()
	repository, err := persistence.NewFileJobRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	// 已有十二次部署，启动后自动清理最早两次。
	for i := range 12 {
		job := domain.Job{ID: fmt.Sprintf("%032x", i+1), Kind: "deploy", Profile: "tenant", Status: domain.JobSuccess,
			CreatedAt: time.Date(2026, 12, 16, 10, i, 0, 0, time.UTC)}
		if err := os.Mkdir(repository.JobDir(job.ID), 0700); err != nil {
			t.Fatal(err)
		}
		if err := repository.Save(&job); err != nil {
			t.Fatal(err)
		}
	}
	service, err := NewService(root)
	if err != nil {
		t.Fatal(err)
	}
	items, err := service.ListJobs("deploy", "tenant")
	if err != nil || len(items) != domain.DeploymentHistoryLimit {
		t.Fatalf("deployment list: count=%d err=%v", len(items), err)
	}
	if items[0].ID != fmt.Sprintf("%032x", 12) || items[9].ID != fmt.Sprintf("%032x", 3) {
		t.Fatalf("latest deployment history out of order: %v", items)
	}
	if _, err := service.GetJob(fmt.Sprintf("%032x", 1), "tenant"); err == nil {
		t.Fatal("old deployment record still exists")
	}
	// 额外的旧运行记录暂不删，但列表仍只显示最近十次。
	old := domain.Job{ID: fmt.Sprintf("%032x", 100), Kind: "deploy", Profile: "tenant", Status: domain.JobRunning}
	if err := os.Mkdir(repository.JobDir(old.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := repository.Save(&old); err != nil {
		t.Fatal(err)
	}
	items, err = service.ListJobs("deploy", "tenant")
	if err != nil || len(items) != domain.DeploymentHistoryLimit || items[9].ID == old.ID {
		t.Fatalf("deployment list exceeds limit: count=%d err=%v", len(items), err)
	}
}

func TestJobLogsStayOutOfPollingList(t *testing.T) {
	service, err := NewService(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job := domain.Job{ID: "0123456789abcdef0123456789abcdef", Kind: "deploy", Profile: "test",
		Status: domain.JobQueued, Steps: domain.NewSteps("校验并解压安装包"), ImportID: "missing"}
	if err := os.Mkdir(service.Jobs.JobDir(job.ID), 0700); err != nil {
		t.Fatal(err)
	}
	// 无有效安装包时在本地失败，不发起任何远端操作。
	service.runJob(job)
	items, err := service.ListJobs(job.Kind, job.Profile)
	if err != nil || len(items) != 1 {
		t.Fatalf("list failed: %v", err)
	}
	if len(items[0].Steps[0].Logs) != 0 {
		t.Fatal("polling list contains detailed logs")
	}
	detail, err := service.GetJob(job.ID, job.Profile)
	if err != nil || len(detail.Steps[0].Logs) == 0 || detail.Steps[0].Status != domain.StepFailed {
		t.Fatalf("detail lost failure logs: %v", err)
	}
	if _, err := service.GetJob(job.ID, "other"); err == nil {
		t.Fatal("other profile can read logs")
	}
}

func TestPreparationFailureHasClickableStep(t *testing.T) {
	job := domain.Job{Status: domain.JobQueued, Steps: domain.NewSteps("准备", "发布")}
	job.Finish(errors.New("准备失败"))
	if job.Steps[0].Status != domain.StepFailed || job.Failure.Step != "准备" || job.Steps[1].Status != domain.StepBlocked {
		t.Fatal("preparation failure has no failed step")
	}
}

func TestInterruptedTimingUsesLastSnapshot(t *testing.T) {
	repository, err := persistence.NewFileJobRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	job := domain.Job{
		ID: "0123456789abcdef0123456789abcdef", Kind: "package", Profile: "test",
		Status: domain.JobQueued, QueuedAt: &base, UpdatedAt: base.Add(3 * time.Second),
		Steps: domain.NewSteps("打包"),
	}
	job.Start(base.Add(time.Second))
	job.Steps[0].SetStatus(domain.StepRunning, "", base.Add(2*time.Second))
	if err := os.Mkdir(repository.JobDir(job.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := persistence.WriteJSON(filepath.Join(repository.JobDir(job.ID), "job.json"), &job); err != nil {
		t.Fatal(err)
	}
	service := Service{Jobs: repository}
	if err := service.interruptJobs(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := repository.Get(job.ID, job.Profile)
	if err != nil {
		t.Fatal(err)
	}
	// 恢复时不得把快照之后的停机时间算入。
	if reloaded.DurationMs != 2000 || reloaded.Steps[0].DurationMs != 1000 ||
		reloaded.Status != domain.JobFailed || !reloaded.TimingEstimated || !reloaded.Steps[0].TimingEstimated {
		t.Fatalf("interrupted timing: %#v", reloaded)
	}
}
