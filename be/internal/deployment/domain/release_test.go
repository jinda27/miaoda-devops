package domain

import (
	"strings"
	"testing"
)

func TestSetApplyReason(t *testing.T) {
	job := Job{Source: App{Type: "full_stack"}, Name: "旧\n应用\u200b", Overwrite: &OverwritePlan{}}
	if err := job.SetApplyReason(""); err != nil || job.ApplyReason != "申请将「旧 应用」的安装包版本发布到生产环境，用于更新现有应用。" {
		t.Fatalf("旧覆盖任务的默认理由错误：%q %v", job.ApplyReason, err)
	}
	// 按 Unicode 字符数校验，合法文本原样传递。
	limit := strings.Repeat("妙", 1000)
	if err := job.SetApplyReason(limit); err != nil || job.ApplyReason != limit {
		t.Fatal("拒绝了合法的单行理由")
	}
	for _, value := range []string{" \t", "升级\n应用", "\u202e改动", "新\u2028版", limit + "搭"} {
		if job.SetApplyReason(value) == nil {
			t.Fatal("接受了非法的理由")
		}
	}
}
