package miaoda

import (
	"context"
	"net/url"
	"time"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/larkcli"
	"app-deployment-platform/internal/diagnostics"
)

// completePublishedRelease 补取同一次发布的地址，不改变已成功的发布结果。
func (s *Client) completePublishedRelease(ctx context.Context, j *domain.Job, work, address string) {
	const stepName = "发布上线"
	detail := "release_id=" + j.ReleaseID
	// 地址可能晚于 finished 出现，最多补查 30 秒。
	if !larkcli.HTTPSURL(address) {
		s.SetStep(j, stepName, domain.StepRunning, "发布已完成，正在获取生产环境地址")
		linkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		address = waitForReleaseURL(linkCtx, 2*time.Second, func(queryCtx context.Context) (releaseStatus, error) {
			var result map[string]any
			err := s.Request(queryCtx, j.Profile, work, "GET",
				Path(j.TargetID, "/releases/"+url.PathEscape(j.ReleaseID)), nil, nil, &result)
			status, payload := releasePayload(result)
			return releaseStatus{Status: status, URL: nestedString(payload, "online_url")}, err
		})
		cancel()
	}
	// 补查失败仅提示缺少地址，不要求重新发布。
	j.OnlineURL = address
	if address == "" {
		detail += "；发布已完成，暂未获取生产环境地址，请在妙搭后台查看，无需重新部署。"
		diagnostics.Record(ctx, "warning", "%s", detail)
	}
	s.SetStep(j, stepName, domain.StepSuccess, detail)
}

func waitForReleaseURL(ctx context.Context, interval time.Duration, query func(context.Context) (releaseStatus, error)) string {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	// 仅接受同一次已完成发布的有效 HTTPS 地址。
	for ctx.Err() == nil {
		status, err := query(ctx)
		if err == nil && status.Status == "finished" && larkcli.HTTPSURL(status.URL) {
			return status.URL
		}
		// 查询失败或地址未生成时继续等待，取消后立即停止。
		select {
		case <-ctx.Done():
			return ""
		case <-ticker.C:
		}
	}
	return ""
}
