package persistence

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app-deployment-platform/internal/deployment/domain"
)

func saveHistoryJob(t *testing.T, repository *FileJobRepository, job *domain.Job) {
	t.Helper()
	if err := os.MkdirAll(repository.JobDir(job.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := repository.Save(job); err != nil {
		t.Fatal(err)
	}
}

func TestDeploymentHistoryDeletesOlderRecordsPerProfile(t *testing.T) {
	repository, err := NewFileJobRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	profiles := []string{"tenant-a", "tenant-b"}
	var jobs []domain.Job
	// 每个账号写入十四次部署，名称和源应用均相同。
	for p, profile := range profiles {
		for i := range 14 {
			job := domain.Job{
				ID: fmt.Sprintf("%032x", p*100+i+1), Kind: "deploy", Profile: profile,
				Name: "应用", Source: domain.App{ID: "app_same"}, Status: domain.JobSuccess,
				CreatedAt: base.Add(time.Duration(i) * time.Minute),
			}
			saveHistoryJob(t, repository, &job)
			jobs = append(jobs, job)
			if err := os.WriteFile(filepath.Join(repository.JobDir(job.ID), "steps.log"), []byte("log"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	packaged := domain.Job{ID: fmt.Sprintf("%032x", 1000), Kind: "package", Profile: profiles[0], Status: domain.JobSuccess}
	saveHistoryJob(t, repository, &packaged)
	imported := filepath.Join(repository.root, "imports", "package.zip")
	if err := os.WriteFile(imported, []byte("source package"), 0600); err != nil {
		t.Fatal(err)
	}
	removed, err := repository.PruneDeploymentHistory()
	if err != nil || removed != 8 {
		t.Fatalf("cleanup: removed=%d err=%v", removed, err)
	}
	// 最新十次保留，较早任务目录连同日志删除。
	for i, job := range jobs {
		_, err := os.Stat(repository.JobDir(job.ID))
		if i%14 < 4 {
			if !os.IsNotExist(err) {
				t.Fatalf("old job directory retained: %s err=%v", job.ID, err)
			}
		} else if err != nil {
			t.Fatalf("recent job lost: %s err=%v", job.ID, err)
		}
	}
	if _, err := repository.Get(packaged.ID, packaged.Profile); err != nil {
		t.Fatalf("package job lost: %v", err)
	}
	if _, err := os.Stat(imported); err != nil {
		t.Fatalf("imported package lost: %v", err)
	}
	if removed, err := repository.PruneDeploymentHistory(); err != nil || removed != 0 {
		t.Fatalf("cleanup is not idempotent: removed=%d err=%v", removed, err)
	}
}

func TestDeploymentHistoryDefersActiveJobDeletion(t *testing.T) {
	repository, err := NewFileJobRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var jobs []domain.Job
	// 最旧的两次仍在运行和排队，其余十次已结束。
	for i := range 12 {
		job := domain.Job{ID: fmt.Sprintf("%032x", i+1), Kind: "deploy", Profile: "tenant", Status: domain.JobSuccess,
			CreatedAt: time.Date(2026, 12, 16, 10, i, 0, 0, time.UTC)}
		if i == 0 {
			job.Status = domain.JobRunning
		} else if i == 1 {
			job.Status = domain.JobQueued
		}
		saveHistoryJob(t, repository, &job)
		jobs = append(jobs, job)
	}
	if removed, err := repository.PruneDeploymentHistory(); err != nil || removed != 0 {
		t.Fatalf("active job deleted: removed=%d err=%v", removed, err)
	}
	// 旧任务结束后才释放其记录和工作目录。
	for i, status := range []string{domain.JobFailed, domain.JobSuccess} {
		jobs[i].Status = status
		if err := repository.Save(&jobs[i]); err != nil {
			t.Fatal(err)
		}
		if removed, err := repository.PruneDeploymentHistory(); err != nil || removed != 1 {
			t.Fatalf("finished old job not deleted: removed=%d err=%v", removed, err)
		}
	}
}
