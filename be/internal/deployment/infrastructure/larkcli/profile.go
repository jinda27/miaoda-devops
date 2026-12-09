package larkcli

import (
	"context"
	"errors"
)

func (c *Client) RemoveProfile(ctx context.Context, name string) (int, error) {
	// 必须显式指定已有配置，禁止默认删除当前账号。
	if name == "" || len(name) > 256 {
		return 400, errors.New("请选择要删除的飞书租户账号")
	}
	profiles, err := c.Profiles(ctx)
	if err != nil {
		return 502, err
	}
	// 通过 CLI 清理配置和关联凭据，保留其他租户配置。
	for _, profile := range profiles {
		if profile.Name != name {
			continue
		}
		if err := c.Run(ctx, c.workDir, "", nil, "profile", "remove", "--", name); err != nil {
			return 502, err
		}
		return 200, nil
	}
	return 404, errors.New("账号配置不存在，请刷新账号列表")
}

func (s *ConfigService) RemoveProfile(ctx context.Context, name string, auth *AuthService) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 配置创建与删除串行执行，避免覆盖 CLI 配置文件。
	if s.current.Status == "pending" {
		return 409, errors.New("正在配置租户，请完成或取消后再删除账号")
	}
	auth.mu.Lock()
	defer auth.mu.Unlock()
	// 授权写入凭据期间禁止删除，避免任务重新写回。
	for _, task := range auth.items {
		if task.Status == "pending" {
			return 409, errors.New("正在授权飞书账号，请授权结束后再删除")
		}
	}
	status, err := s.client.RemoveProfile(ctx, name)
	if err == nil {
		delete(auth.items, name)
		// 清除过期的同名配置任务，防止旧二维码重新创建账号。
		if s.current.Name == name {
			s.current = TenantConfiguration{}
		}
	}
	return status, err
}
