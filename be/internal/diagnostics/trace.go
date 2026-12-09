package diagnostics

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
)

const MaxEntries = 120
const MaxMessageRunes = 8000

var (
	ansi        = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	urlSecret   = regexp.MustCompile(`(?i)(https?://)[^/\s@]+@`)
	authSecret  = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[^\s"']+`)
	namedSecret = regexp.MustCompile(`(?i)(["']?\b(?:[a-z0-9_]*(?:token|secret|password|api_?key)|authorization)\b["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;&}\]]+)`)
)

type Entry struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

type Trace struct {
	mu        sync.Mutex
	jobID     string
	step      string
	entries   map[string][]Entry
	truncated map[string]bool
}

type contextKey struct{}

func NewTrace(jobID, step string, entries map[string][]Entry, truncated map[string]bool) *Trace {
	if entries == nil {
		entries = map[string][]Entry{}
	}
	if truncated == nil {
		truncated = map[string]bool{}
	}
	return &Trace{jobID: jobID, step: step, entries: entries, truncated: truncated}
}

func WithTrace(ctx context.Context, trace *Trace) context.Context {
	return context.WithValue(ctx, contextKey{}, trace)
}

func (t *Trace) SetStep(step string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.step = step
}

func (t *Trace) Record(level, message string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	message = Sanitize(message)
	// 保留步骤末尾日志，限制长任务占用的空间。
	entries := append(t.entries[t.step], Entry{Time: time.Now(), Level: level, Message: message})
	if len(entries) > MaxEntries {
		entries = entries[len(entries)-MaxEntries:]
		t.truncated[t.step] = true
	}
	t.entries[t.step] = entries
	log.Printf("[diagnostic] job_id=%s step=%q level=%s message=%q", t.jobID, t.step, level, message)
}

func (t *Trace) Snapshot() (map[string][]Entry, map[string]bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entries, truncated := map[string][]Entry{}, map[string]bool{}
	// 复制切片，避免并发命令修改正在持久化的快照。
	for key, values := range t.entries {
		entries[key] = append([]Entry(nil), values...)
		truncated[key] = t.truncated[key]
	}
	return entries, truncated
}

func Record(ctx context.Context, level, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if trace, ok := ctx.Value(contextKey{}).(*Trace); ok {
		trace.Record(level, message)
		return
	}
	log.Printf("[diagnostic] level=%s message=%q", level, Sanitize(message))
}

func Output(ctx context.Context, label string, output []byte) {
	// 空输出无需产生额外日志。
	if text := strings.TrimSpace(string(output)); text != "" {
		Record(ctx, "error", "%s：\n%s", label, text)
	}
}

func Sanitize(value string) string {
	value = ansi.ReplaceAllString(value, "")
	value = urlSecret.ReplaceAllString(value, "${1}[凭据已脱敏]@")
	value = authSecret.ReplaceAllString(value, "$1 [已脱敏]")
	value = namedSecret.ReplaceAllString(value, "$1[已脱敏]")
	value = strings.ReplaceAll(value, "\r\n", "\n")
	runes := []rune(value)
	// 脱敏后再截断，避免留下不完整的凭据。
	if len(runes) > MaxMessageRunes {
		return string(runes[:MaxMessageRunes]) + "\n…日志内容过长，已截断"
	}
	return value
}
