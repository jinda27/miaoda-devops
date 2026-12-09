package diagnostics

import (
	"context"
	"strings"
	"sync"
	"testing"
)

func TestSanitizeCredentialsBeforeTruncation(t *testing.T) {
	input := "\x1b[31mfatal:\x1b[0m https://oauth2:git-value@example.com/repo " +
		`{"access_token":"json-value","refresh_token": "refresh-value","app_secret":"app-value","password":"space value"}` +
		"\nAuthorization: Bearer bearer-value\napi_key=query-value"
	clean := Sanitize(input)
	// 各类凭据都不应进入日志，诊断信息仍须保留。
	for _, secret := range []string{"git-value", "json-value", "refresh-value", "app-value", "space value", "bearer-value", "query-value", "\x1b"} {
		if strings.Contains(clean, secret) {
			t.Fatalf("credential remained: %s", secret)
		}
	}
	if !strings.Contains(clean, "fatal:") || !strings.Contains(clean, "example.com/repo") {
		t.Fatal("useful diagnostics were removed")
	}
	long := Sanitize(strings.Repeat("错", MaxMessageRunes+1))
	if !strings.Contains(long, "已截断") {
		t.Fatal("long output was not bounded")
	}
}

func TestConcurrentTraceBoundsAndSnapshotIsolation(t *testing.T) {
	trace := NewTrace("test", "执行 DDL", nil, nil)
	ctx := WithTrace(context.Background(), trace)
	var group sync.WaitGroup
	// 模拟 DDL 并发请求，验证日志收集没有覆盖或竞争。
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for n := 0; n < 20; n++ {
				Record(ctx, "info", "SQL %d", n)
			}
		}()
	}
	group.Wait()
	entries, truncated := trace.Snapshot()
	if len(entries["执行 DDL"]) != MaxEntries || !truncated["执行 DDL"] {
		t.Fatal("concurrent log bound failed")
	}
	entries["执行 DDL"][0].Message = "mutated"
	trace.SetStep("发布上线")
	Record(ctx, "error", "构建失败 password=hidden")
	snapshot, _ := trace.Snapshot()
	if snapshot["执行 DDL"][0].Message == "mutated" ||
		len(snapshot["发布上线"]) != 1 || strings.Contains(snapshot["发布上线"][0].Message, "hidden") {
		t.Fatal("snapshot isolation or step attribution failed")
	}
}
