package application

import (
	"context"
	"errors"
	"path/filepath"

	gitinfra "app-deployment-platform/internal/deployment/infrastructure/git"
	"app-deployment-platform/internal/deployment/infrastructure/larkcli"
	"app-deployment-platform/internal/deployment/infrastructure/miaoda"
)

func (s *Service) exportDevelopmentSource(ctx context.Context, work, profile, appID, output string) error {
	var result struct {
		Data struct {
			Repository string `json:"repository_url"`
		} `json:"data"`
	}
	if err := s.Lark.Run(ctx, work, profile, &result, "apps", "+git-credential-init",
		"--app-id", appID, "--as", "user", "--json"); err != nil {
		return err
	}
	// 只接受不含凭据的 HTTPS 仓库地址。
	if !larkcli.HTTPSURL(result.Data.Repository) {
		return errors.New("妙搭未返回有效的 Git 仓库地址")
	}
	env, err := s.Lark.ScopedEnvironment(work, profile)
	if err != nil {
		return err
	}
	ctx = gitinfra.WithEnvironment(ctx, env)
	repo := filepath.Join(work, "repo")
	// 源码分支不存在时停止，禁止回退到已发布代码。
	if _, err := s.Miaoda.Git.Command(ctx, work, "clone", "--depth=1", "--single-branch",
		"--branch", miaoda.Branch, "--", result.Data.Repository, repo); err != nil {
		return err
	}
	// Git 归档只包含当前开发提交的源码，不包含仓库内部文件。
	_, err = s.Miaoda.Git.Command(ctx, repo, "archive", "--format=zip",
		"--output="+filepath.ToSlash(output), "HEAD")
	return err
}
