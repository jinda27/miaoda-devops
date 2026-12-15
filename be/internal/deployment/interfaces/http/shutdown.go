package httpapi

import (
	"net/http"
	"sync"
)

// RegisterShutdownRoute 在响应完成后通知主进程退出。
func RegisterShutdownRoute(mux *http.ServeMux, ready func() error, stop func()) {
	var once sync.Once
	mux.HandleFunc("POST /api/shutdown", func(w http.ResponseWriter, r *http.Request) {
		// 正在执行的任务完成后再关闭，避免中断远端变更。
		if err := ready(); err != nil {
			failJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "stopping"})
		defer once.Do(stop)
	})
}
