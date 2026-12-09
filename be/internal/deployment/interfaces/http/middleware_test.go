package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalOnlyRequiresHeaderForDeletion(t *testing.T) {
	// 删除与其他写操作共用本机页面请求校验。
	for _, header := range []string{"", "1"} {
		request := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/api/profiles/tenant", nil)
		request.Header.Set("X-Platform-Request", header)
		response := httptest.NewRecorder()
		handler := LocalOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		handler.ServeHTTP(response, request)
		want := http.StatusForbidden
		if header == "1" {
			want = http.StatusNoContent
		}
		if response.Code != want {
			t.Fatalf("header=%q status=%d want=%d", header, response.Code, want)
		}
	}
}

func TestShouldLogRequest(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		status int
		want   bool
	}{
		{name: "成功轮询", method: http.MethodGet, path: "/api/jobs", status: http.StatusOK, want: false},
		{name: "失败轮询", method: http.MethodGet, path: "/api/jobs", status: http.StatusInternalServerError, want: true},
		{name: "任务状态轮询", method: http.MethodGet, path: "/api/jobs/id", status: http.StatusOK, want: false},
		{name: "健康检查", method: http.MethodGet, path: "/api/health", status: http.StatusOK, want: false},
		{name: "当前租户任务", method: http.MethodGet, path: "/api/tenants", status: http.StatusOK, want: false},
		{name: "租户配置轮询", method: http.MethodGet, path: "/api/tenants/id", status: http.StatusOK, want: false},
		{name: "授权轮询", method: http.MethodGet, path: "/api/auth/id", status: http.StatusOK, want: false},
		{name: "失败授权轮询", method: http.MethodGet, path: "/api/auth/id", status: http.StatusNotFound, want: true},
		{name: "失败健康检查", method: http.MethodGet, path: "/api/health", status: http.StatusInternalServerError, want: true},
		{name: "下载安装包", method: http.MethodGet, path: "/api/jobs/id/download", status: http.StatusOK, want: true},
		{name: "读取账号列表", method: http.MethodGet, path: "/api/cli", status: http.StatusOK, want: true},
		{name: "创建任务", method: http.MethodPost, path: "/api/jobs", status: http.StatusAccepted, want: true},
	}
	// 覆盖轮询过滤边界。
	for _, item := range tests {
		t.Run(item.name, func(t *testing.T) {
			if got := shouldLogRequest(item.method, item.path, item.status); got != item.want {
				t.Fatalf("shouldLogRequest() = %t, want %t", got, item.want)
			}
		})
	}
}
