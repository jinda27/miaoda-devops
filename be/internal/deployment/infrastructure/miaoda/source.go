package miaoda

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"time"

	"app-deployment-platform/internal/deployment/domain"
)

func (s *Client) DeploySource(ctx context.Context, j *domain.Job, work, source string) error {
	const create = "创建/复用应用"
	const push = "提交并推送代码"

	resumeIndex := domain.StepIndex(j.Steps, j.ResumeFrom)
	setStep := func(key, status, detail string) {
		index := domain.StepIndex(j.Steps, key)
		// 保留断点前已完成步骤，仅在前置校验失败时覆盖。
		if resumeIndex > 0 && index >= 0 && index < resumeIndex && status != "failed" {
			return
		}
		s.SetStep(j, key, status, detail)
	}

	setStep(create, "running", "")
	if j.TargetID == "" {
		if err := s.checkTargetName(ctx, j); err != nil {
			return err
		}
		var created struct {
			Data struct {
				ID string `json:"app_id"`
			} `json:"data"`
		}
		if err := s.Lark.Run(ctx, work, j.Profile, &created, "apps", "+create", "--as", "user",
			"--app-type", j.Source.Type, "--name="+j.Name, "--description="+j.Source.Description, "--json"); err != nil {
			return fmt.Errorf("创建请求失败，请在妙搭检查是否已生成同名应用后再操作：%w", err)
		}
		if !domain.AppIDPattern.MatchString(created.Data.ID) {
			return errors.New("妙搭未返回目标应用 ID，请在妙搭核对创建结果")
		}
		j.TargetID = created.Data.ID
		if err := s.Jobs.Save(j); err != nil {
			return errors.New("应用已创建，但无法保存目标应用 ID")
		}
	}
	setStep(create, "success", j.TargetID)
	if j.ReleaseID == "" {
		setStep(push, "running", "")
		if err := s.pushSource(ctx, j, work, source); err != nil {
			return err
		}
		setStep(push, "success", "")
	} else {
		setStep(push, "skipped", "代码已推送，继续查询上一次发布")
	}
	return s.PublishRelease(ctx, j, work)
}

func (s *Client) checkTargetName(ctx context.Context, j *domain.Job) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cursor := ""
	for {
		result, err := s.ListApps(ctx, j.Profile, j.Name, cursor, "")
		if err != nil {
			return err
		}
		for _, app := range result.Items {
			if app.Name == j.Name {
				return errors.New("目标租户已有同名应用，请返回导入区使用其他应用名称")
			}
		}
		next := result.NextCursor()
		if next == "" {
			return nil
		}
		if next == cursor {
			return errors.New("无法完成应用重名检查，请稍后重试")
		}
		cursor = next
	}
}

func (s *Client) pushSource(ctx context.Context, j *domain.Job, work, source string) error {
	ctx, err := s.gitContext(ctx, j.Profile, work)
	if err != nil {
		return err
	}
	var credentials struct {
		Data struct {
			Repo  string `json:"repository_url"`
			Name  string `json:"commit_author_name"`
			Email string `json:"commit_author_email"`
		} `json:"data"`
	}
	if err := s.Lark.Run(ctx, work, j.Profile, &credentials, "apps", "+git-credential-init", "--as", "user", "--app-id", j.TargetID, "--json"); err != nil {
		return err
	}
	repo := credentials.Data.Repo
	address, err := url.Parse(repo)
	if err != nil || address.Scheme != "https" || address.Hostname() == "" || address.User != nil {
		return errors.New("妙搭未返回有效的 Git 仓库地址")
	}
	target := filepath.Join(work, "repo")
	if _, err := s.Git.Command(ctx, work, "clone", "--depth=1", "--", repo, target); err != nil {
		return err
	}
	if _, err := s.Git.Command(ctx, target, "checkout", Branch); err != nil {
		if _, err := s.Git.Command(ctx, target, "checkout", "-b", Branch); err != nil {
			return err
		}
	}
	if err := s.Git.ReplaceSource(ctx, source, target); err != nil {
		return err
	}
	if _, err := s.Git.Command(ctx, target, "add", "-A"); err != nil {
		return err
	}
	changed, err := s.Git.Command(ctx, target, "diff", "--cached", "--name-only")
	if err != nil {
		return err
	}
	if changed != "" {
		name, email := credentials.Data.Name, credentials.Data.Email
		if name == "" {
			name = "Miaoda Deployment"
		}
		if email == "" {
			email = "deployment@noreply"
		}
		if _, err := s.Git.Command(ctx, target, "-c", "user.name="+name, "-c", "user.email="+email,
			"commit", "-m", "Deploy Miaoda package"); err != nil {
			return err
		}
	}
	_, err = s.Git.Command(ctx, target, "push", "origin", Branch)
	return err
}
