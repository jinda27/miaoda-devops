package miaoda

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/deployment/infrastructure/larkcli"
	"app-deployment-platform/internal/diagnostics"
)

type releaseStatus struct {
	Status string
	URL    string
}

// PublishRelease 在需要时提交申请，并只跟踪本次发布。
func (s *Client) PublishRelease(ctx context.Context, j *domain.Job, work string) error {
	s.SetStep(j, "发布上线", domain.StepRunning, "")
	// 从审批或查询中断恢复时，只读取已有发布。
	if j.ReleaseID == "" {
		id, err := s.createRelease(ctx, j, work, j.ApprovalRequired)
		// 仅明确的缺参拒绝允许补交一次；超时、权限错误和未知结果绝不重发。
		if !j.ApprovalRequired && j.Source.Type != "html" && missingApplyReason(err) {
			diagnostics.Record(ctx, "info", "妙搭要求填写发布理由，首次申请被拒绝，现补充理由提交")
			id, err = s.createRelease(ctx, j, work, true)
		}
		if err != nil {
			return fmt.Errorf("创建发布失败：%w", err)
		}
		if id == "" {
			return errors.New("妙搭未返回发布 ID，请先核对目标应用发布记录")
		}
		j.ReleaseID = id
		// 查询前先保存 ID，重启后可复用同一条审批。
		if err := s.Jobs.Save(j); err != nil {
			return errors.New("发布已创建，但无法保存发布 ID")
		}
	}
	// 用户已确认目标要求审批，收到发布 ID 即交接，无须轮询上线结果。
	if j.ApprovalRequired {
		return domain.ErrReleaseSubmitted
	}
	pollCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	path := Path(j.TargetID, "/releases/"+url.PathEscape(j.ReleaseID))
	failures, previous := 0, ""
	// 构建期间轮询，识别到人工审批则立即释放任务执行器。
	for {
		var detail map[string]any
		if err := s.Request(pollCtx, j.Profile, work, "GET", path, nil, nil, &detail); err != nil {
			failures++
			if failures >= 3 {
				return fmt.Errorf("发布状态连续查询失败：%w", err)
			}
		} else {
			failures = 0
			status, payload := releasePayload(detail)
			if status != previous {
				diagnostics.Record(ctx, "info", "发布 %s 状态：%s", j.ReleaseID, status)
				previous = status
			}
			// 终态优先，审批节点信息可能晚于发布结果更新。
			switch status {
			case "finished":
				s.completePublishedRelease(ctx, j, work, nestedString(payload, "online_url"))
				return nil
			case "failed":
				j.ReleaseID = ""
				return errors.New("妙搭发布失败：" + strings.Join(releaseFailureDetails(payload), "；"))
			}
			if pending, link := pendingApproval(payload); pending {
				j.ApprovalURL, j.OnlineURL = link, ""
				return fmt.Errorf("妙搭正在等待审批负责人处理。%w", domain.ErrReleaseSubmitted)
			}
			// 无明确审批节点时不推断审批人，也不另建发布。
			if status != "publishing" {
				return fmt.Errorf("%w（发布 %s，状态 %q）", domain.ErrAwaitingResult, j.ReleaseID, status)
			}
		}
		select {
		case <-pollCtx.Done():
			return errors.New("发布状态查询超时，可重试查询同一个发布")
		case <-ticker.C:
		}
	}
}

func (s *Client) createRelease(ctx context.Context, j *domain.Job, work string, withReason bool) (string, error) {
	args := []string{"apps", "+release-create", "--as", "user", "--app-id", j.TargetID, "--branch", Branch, "--json"}
	reason := ""
	// 创意应用永远不传理由；其他应用只在已知需要时传入。
	if withReason && j.Source.Type != "html" {
		if err := j.SetApplyReason(j.ApplyReason); err != nil {
			return "", err
		}
		reason = j.ApplyReason
		args = append(args, "--apply-reason", reason)
	}
	var created struct {
		Data struct {
			ID string `json:"release_id"`
		} `json:"data"`
	}
	if err := s.Lark.Run(ctx, work, j.Profile, &created, args...); err != nil {
		return "", err
	}
	j.SubmittedReason = reason
	return created.Data.ID, nil
}

func missingApplyReason(err error) bool {
	var api *larkcli.CLIError
	// 错误码也用于其他必填参数，必须同时核对参数名。
	if !errors.As(err, &api) || api.Type != "api" || api.Code != 400000079 {
		return false
	}
	msg := strings.Join(strings.Fields(api.Message), "")
	return msg == "缺少必填参数applyReason" || msg == "缺少必填参数apply_reason"
}

func pendingApproval(payload map[string]any) (bool, string) {
	node, _ := payload["current_node_info"].(map[string]any)
	// 原始发布节点可能使用驼峰，CLI 规范化后为下划线。
	status := nestedString(node, "current_status")
	if status == "" {
		status = nestedString(node, "currentStatus")
	}
	if status != "PENDING" {
		return false, ""
	}
	result, _ := node["result"].(map[string]any)
	for _, key := range []string{"approval_url", "approvalURL"} {
		// 仅向用户展示有效的 HTTPS 审批入口。
		if link := nestedString(result, key); larkcli.HTTPSURL(link) {
			return true, link
		}
	}
	return true, ""
}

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
