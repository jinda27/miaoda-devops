package application

import (
	"context"
	"errors"
	"log"
	"path/filepath"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/persistence"
)

func (s *Service) RetryDeploy(ctx context.Context, id, profile string) (domain.Job, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 账号校验和重试入队保持原子性，避免与删除交错。
	if _, err := s.Lark.SelectProfile(ctx, profile, true); err != nil {
		return domain.Job{}, 401, err
	}
	job, err := s.Jobs.Get(id, profile)
	if err != nil || job.Kind != "deploy" || (job.Status != domain.JobFailed && !job.WaitingForRelease()) {
		return domain.Job{}, 409, errors.New("当前任务无法重新部署")
	}
	// 审批查询绑定原目标和原发布 ID，缺失时不能退回创建发布。
	if job.WaitingForRelease() {
		if job.ReleaseID == "" || !domain.AppIDPattern.MatchString(job.TargetID) {
			return domain.Job{}, 409, errors.New("缺少原发布记录，请在妙搭后台核对审批结果")
		}
	} else {
		s.readDeployState(&job)
	}
	if job.Overwrite != nil {
		items, err := s.Jobs.List()
		if err != nil {
			return domain.Job{}, 500, errors.New("无法读取目标应用的部署记录")
		}
		for _, item := range items {
			if item.ID != job.ID && item.Kind == "deploy" && item.TargetID == job.TargetID &&
				(item.HoldsTarget() || item.CreatedAt.After(job.CreatedAt)) {
				return domain.Job{}, 409, errors.New("目标应用已有其他或更新的部署任务，请使用最新的任务记录")
			}
		}
	}
	if err := job.PrepareRetry(); err != nil {
		return domain.Job{}, 409, err
	}
	if err := persistence.WriteJSON(filepath.Join(s.Jobs.JobDir(job.ID), "job.json"), &job); err != nil {
		return domain.Job{}, 500, errors.New("无法保存本地任务")
	}
	log.Printf("[job] retry_queued job_id=%s profile=%q resume_from=%q target_id=%s",
		job.ID, job.Profile, job.ResumeFrom, job.TargetID)
	go s.runJob(job)
	return job, 202, nil
}

func (s *Service) Repackage(ctx context.Context, id, profile string) (domain.Job, int, error) {
	previous, err := s.Jobs.Get(id, profile)
	// 仅失败的打包任务允许重新完整执行。
	if err != nil || previous.Kind != "package" || previous.Status != domain.JobFailed {
		return domain.Job{}, 409, errors.New("当前任务无法重新打包")
	}
	if !domain.AppIDPattern.MatchString(previous.Source.ID) {
		return domain.Job{}, 409, errors.New("原任务缺少应用信息，无法重新打包")
	}
	log.Printf("[job] repackage_requested previous_job_id=%s profile=%q source_app_id=%s",
		previous.ID, previous.Profile, previous.Source.ID)
	return s.StartPackage(ctx, profile, previous.Source.ID)
}
