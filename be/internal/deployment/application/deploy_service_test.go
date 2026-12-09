package application

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/persistence"
)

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
