package miaoda

import (
	"context"
	"errors"
	"fmt"
	"strings"

	gitinfra "app-deployment-platform/internal/deployment/infrastructure/git"
	"app-deployment-platform/internal/diagnostics"
)

func (c *Client) gitContext(ctx context.Context, profile, work string) (context.Context, error) {
	if strings.TrimSpace(profile) == "" {
		return ctx, errors.New("Git 操作缺少所选飞书账号")
	}
	env, err := c.Lark.ScopedEnvironment(work, profile)
	if err != nil {
		return ctx, fmt.Errorf("准备 Git 账号环境失败：%w", err)
	}
	diagnostics.Record(ctx, "info", "Git 凭据助手固定使用账号：%s", profile)
	return gitinfra.WithEnvironment(ctx, env), nil
}
