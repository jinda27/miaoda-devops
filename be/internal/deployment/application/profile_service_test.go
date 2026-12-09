package application

import (
	"context"
	"os"
	"testing"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/persistence"
)

func TestRemoveProfileBlocksActiveJobs(t *testing.T) {
	// 排队和执行中的任务都必须保留凭据。
	for _, status := range []string{domain.JobQueued, domain.JobRunning} {
		t.Run(status, func(t *testing.T) {
			repository, err := persistence.NewFileJobRepository(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			job := domain.Job{ID: "0123456789abcdef0123456789abcdef", Profile: "tenant", Status: status}
			if err := os.Mkdir(repository.JobDir(job.ID), 0700); err != nil {
				t.Fatal(err)
			}
			if err := repository.Save(&job); err != nil {
				t.Fatal(err)
			}
			service := Service{Jobs: repository}
			code, err := service.RemoveProfile(context.Background(), "tenant")
			if code != 409 || err == nil {
				t.Fatalf("未拦截使用中的账号：status=%d err=%v", code, err)
			}
		})
	}
}
