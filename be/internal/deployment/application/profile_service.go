package application

import (
	"context"
	"errors"

	"app-deployment-platform/internal/deployment/domain"
)

func (s *Service) RemoveProfile(ctx context.Context, name string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.Jobs.List()
	if err != nil {
		return 500, errors.New("无法读取本地任务，请稍后重试")
	}
	// 保留排队及运行中任务所需的账号凭据。
	for _, job := range items {
		if job.Profile == name && (job.Status == domain.JobQueued || job.Status == domain.JobRunning) {
			return 409, errors.New("该账号有进行中的打包或部署任务，请任务结束后再删除")
		}
	}
	return s.Config.RemoveProfile(ctx, name, s.Auth)
}
