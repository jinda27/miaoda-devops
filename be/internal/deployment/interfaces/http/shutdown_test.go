package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestShutdownRequiresLocalPageAndRunsOnce(t *testing.T) {
	stops := 0
	mux := http.NewServeMux()
	RegisterShutdownRoute(mux, func() error { return nil }, func() { stops++ })
	handler := LocalOnly(mux)
	// 普通 GET、外部主机和未带页面标记的请求不能关闭服务。
	for _, item := range []struct {
		method, host, header string
		status               int
	}{
		{http.MethodGet, "127.0.0.1", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "example.com", "1", http.StatusForbidden},
		{http.MethodPost, "127.0.0.1", "", http.StatusForbidden},
		{http.MethodPost, "127.0.0.1", "1", http.StatusAccepted},
		{http.MethodPost, "127.0.0.1", "1", http.StatusAccepted},
	} {
		request := httptest.NewRequest(item.method, "http://"+item.host+"/api/shutdown", nil)
		request.Header.Set("X-Platform-Request", item.header)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != item.status {
			t.Fatalf("method=%s host=%s status=%d want=%d", item.method, item.host, response.Code, item.status)
		}
	}
	if stops != 1 {
		t.Fatalf("关闭回调应仅执行一次，实际 %d 次", stops)
	}
}

func TestShutdownPreservesServiceWhenTasksAreRunning(t *testing.T) {
	mux := http.NewServeMux()
	stopped := false
	RegisterShutdownRoute(mux, func() error { return errors.New("请等待任务完成") }, func() { stopped = true })
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/shutdown", nil)
	request.Header.Set("X-Platform-Request", "1")
	response := httptest.NewRecorder()
	LocalOnly(mux).ServeHTTP(response, request)
	if stopped || response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "请等待任务完成") {
		t.Fatalf("进行中任务未阻止关闭：stopped=%t status=%d body=%s", stopped, response.Code, response.Body.String())
	}
}
