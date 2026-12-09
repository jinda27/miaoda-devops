package miaoda

import (
	"context"
	"fmt"

	"app-deployment-platform/internal/deployment/domain"
	"app-deployment-platform/internal/diagnostics"
)

func (c *Client) RecordJob(ctx context.Context, job *domain.Job) context.Context {
	entries, truncated := map[string][]diagnostics.Entry{}, map[string]bool{}
	// 断点续跑保留此前步骤的异常日志。
	for _, step := range job.Steps {
		entries[step.Key] = append([]diagnostics.Entry(nil), step.Logs...)
		truncated[step.Key] = step.LogsTruncated
	}
	key := job.ResumeFrom
	if key == "" && len(job.Steps) > 0 {
		key = job.Steps[0].Key
	}
	trace := diagnostics.NewTrace(job.ID, key, entries, truncated)
	c.traces.Store(job.ID, trace)
	return diagnostics.WithTrace(ctx, trace)
}

func (c *Client) FlushJobLogs(job *domain.Job) {
	value, ok := c.traces.Load(job.ID)
	if !ok {
		return
	}
	entries, truncated := value.(*diagnostics.Trace).Snapshot()
	// 仅在步骤边界由任务线程更新快照。
	for i := range job.Steps {
		job.Steps[i].Logs = entries[job.Steps[i].Key]
		job.Steps[i].LogsTruncated = truncated[job.Steps[i].Key]
	}
}

func (c *Client) EndJobLogging(job *domain.Job) {
	c.FlushJobLogs(job)
	c.traces.Delete(job.ID)
}

func (c *Client) recordStep(job *domain.Job, key, status, detail string) {
	value, ok := c.traces.Load(job.ID)
	if !ok {
		return
	}
	trace := value.(*diagnostics.Trace)
	trace.SetStep(key)
	level := "info"
	if status == domain.StepFailed {
		level = "error"
	} else if status == domain.StepWarning {
		level = "warning"
	}
	trace.Record(level, fmt.Sprintf("步骤状态：%s；%s", status, detail))
	c.FlushJobLogs(job)
}
