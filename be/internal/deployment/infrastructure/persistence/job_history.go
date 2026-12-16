package persistence

import (
	"os"
	"sort"

	"app-deployment-platform/internal/deployment/domain"
)

func (r *FileJobRepository) PruneDeploymentHistory() (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	jobs, err := r.List()
	if err != nil {
		return 0, err
	}
	sort.Slice(jobs, func(i, j int) bool {
		// 相同创建时间按任务 ID 固定顺序。
		if jobs[i].CreatedAt.Equal(jobs[j].CreatedAt) {
			return jobs[i].ID > jobs[j].ID
		}
		return jobs[i].CreatedAt.After(jobs[j].CreatedAt)
	})
	counts := make(map[string]int)
	removed := 0
	// 每个账号仅保留最近十次部署，打包记录不参与清理。
	for _, job := range jobs {
		// 仅删除具有合法目录和账号的部署任务。
		if job.Kind != "deploy" || job.Profile == "" || !domain.ObjectIDPattern.MatchString(job.ID) {
			continue
		}
		counts[job.Profile]++
		// 较早的运行中任务结束后再清理。
		if counts[job.Profile] <= domain.DeploymentHistoryLimit ||
			(job.Status != domain.JobSuccess && job.Status != domain.JobFailed) {
			continue
		}
		// 整体移除旧记录、日志和任务临时文件。
		if err := os.RemoveAll(r.JobDir(job.ID)); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
