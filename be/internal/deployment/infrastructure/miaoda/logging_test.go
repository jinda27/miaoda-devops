package miaoda

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app-deployment-platform/internal/deployment/domain"
	gitinfra "app-deployment-platform/internal/deployment/infrastructure/git"
	"app-deployment-platform/internal/deployment/infrastructure/larkcli"
	"app-deployment-platform/internal/deployment/infrastructure/persistence"
	"app-deployment-platform/internal/diagnostics"
)

func TestGitFailureLogsPersistAcrossRetry(t *testing.T) {
	root := t.TempDir()
	repository, err := persistence.NewFileJobRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	job := domain.Job{ID: "0123456789abcdef0123456789abcdef", Profile: "test",
		Status: domain.JobRunning, Steps: domain.NewSteps("提交并推送代码", "发布上线")}
	if err := os.Mkdir(repository.JobDir(job.ID), 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf 'remote: permission denied\\npassword=test-secret\\n' >&2\nexit 128\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	client := NewClient(root, larkcli.NewClient(root), repository, gitinfra.NewRepository())
	ctx := client.RecordJob(context.Background(), &job)
	client.SetStep(&job, job.Steps[0].Key, domain.StepRunning, "")
	_, commandErr := client.Git.Command(ctx, root, "push", "origin", Branch)
	if commandErr == nil {
		t.Fatal("expected simulated push failure")
	}
	job.Finish(commandErr)
	client.SetStep(&job, job.Steps[0].Key, domain.StepFailed, job.Message)
	client.EndJobLogging(&job)
	if err := repository.Save(&job); err != nil {
		t.Fatal(err)
	}
	reloaded, err := repository.Get(job.ID, job.Profile)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	// 刷新读取到的日志必须保留底层错误并移除凭据。
	for _, entry := range reloaded.Steps[0].Logs {
		found = found || strings.Contains(entry.Message, "permission denied")
		if strings.Contains(entry.Message, "test-secret") {
			t.Fatal("credential was persisted")
		}
	}
	if !found || reloaded.Steps[1].Status != domain.StepBlocked || len(reloaded.Steps[1].Logs) != 0 {
		t.Fatal("failure logs were lost or attributed to a blocked step")
	}
	oldCount := len(reloaded.Steps[0].Logs)
	if err := reloaded.PrepareRetry(); err != nil {
		t.Fatal(err)
	}
	ctx = client.RecordJob(context.Background(), &reloaded)
	client.SetStep(&reloaded, reloaded.ResumeFrom, domain.StepRunning, "")
	diagnostics.Record(ctx, "info", "再次推送")
	client.EndJobLogging(&reloaded)
	if len(reloaded.Steps[0].Logs) <= oldCount {
		t.Fatal("retry discarded prior failure logs")
	}
}
