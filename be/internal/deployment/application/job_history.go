package application

import "log"

func (s *Service) pruneDeploymentHistory() {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed, err := s.Jobs.PruneDeploymentHistory()
	// 清理失败保留任务执行结果，记录原因供排查。
	if err != nil {
		log.Printf("[job] history_cleanup_failed removed=%d error=%q", removed, err)
		return
	}
	// 仅在实际删除记录时输出清理结果。
	if removed > 0 {
		log.Printf("[job] history_cleaned kind=deploy removed=%d", removed)
	}
}
