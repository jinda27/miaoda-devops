package miaoda

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseDeploymentDocuments(t *testing.T) {
	dir := t.TempDir()
	rolesPath := filepath.Join(dir, "roles.md")
	automationPath := filepath.Join(dir, "automation.md")
	envPath := filepath.Join(dir, "env.md")

	rolesText := "```yaml\nroles:\n  - role_id: system_admin\n    name: 系统管理员\n    description: \"完整权限\"\n    admin: true\n```\n"
	automationText := "```yaml\nautomations:\n  - name: hourly\n    description: 每小时执行\n    trigger_type: cron\n    cron: \"0 * * * *\"\n    timezone: Asia/Shanghai\n    status: enabled\n```\n"
	envText := "```yaml\nenv_vars:\n  - key: API_KEY\n    value: secret\n    envs: [dev, online]\n```\n"
	// 写入三类部署文档。
	for path, content := range map[string]string{
		rolesPath: rolesText, automationPath: automationText, envPath: envText,
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	roles, adminID, err := parseRolesDocument(rolesPath)
	if err != nil || len(roles) != 1 || adminID != "system_admin" {
		t.Fatalf("角色解析异常：roles=%#v admin=%s err=%v", roles, adminID, err)
	}
	triggers, err := parseAutomationDocument(automationPath)
	if err != nil || len(triggers) != 1 {
		t.Fatalf("自动化解析异常：triggers=%#v err=%v", triggers, err)
	}
	condition, ok := triggers[0]["cron_condition"].(map[string]any)
	if !ok || condition["cron"] != "0 * * * *" {
		t.Fatalf("cron 条件解析异常：%#v", triggers[0])
	}
	envs, err := parseEnvDocument(envPath)
	if err != nil || len(envs) != 1 || len(envs[0].Envs) != 2 || !envs[0].HasValue {
		t.Fatalf("环境变量解析异常：envs=%#v err=%v", envs, err)
	}
}

func TestWebhookAllowlistPayload(t *testing.T) {
	const ips = `["192.0.2.1","2001:db8::2"]`
	for _, tc := range []struct{ name, field, want string }{
		{"字段缺失", "", `{}`},
		{"空数组", "[]", `{"white_ip_list":[]}`},
		{"旧包空数组", `"[]"`, `{"white_ip_list":[]}`},
		{"多地址", ips, `{"white_ip_list":` + ips + `}`},
		{"旧包多地址", `"[\"192.0.2.1\",\"2001:db8::2\"]"`, `{"white_ip_list":` + ips + `}`},
		{"逗号分隔", `192.0.2.1, 2001:db8::2`, `{"white_ip_list":` + ips + `}`},
		{"非法地址", `["192.0.2.1","bad"]`, ""},
		{"不支持网段", `"192.0.2.0/24"`, ""},
		{"损坏的旧数组", `"[bad"`, ""},
		{"非列表", `true`, ""},
	} {
		// 使用打包文档经部署器转换后的实际 JSON 检查类型与内容。
		t.Run(tc.name, func(t *testing.T) {
			text := "```yaml\nautomations:\n  - name: logs_hook\n    trigger_type: webhook\n"
			// 缺失与显式空数组应生成不同的请求。
			if tc.field != "" {
				text += "    white_ip_list: " + tc.field + "\n"
			}
			path := filepath.Join(t.TempDir(), "automation.md")
			if err := os.WriteFile(path, []byte(text+"```\n"), 0600); err != nil {
				t.Fatal(err)
			}
			triggers, err := parseAutomationDocument(path)
			// 无效输入应指出触发器和字段，不生成无来源限制的请求。
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "logs_hook 的 white_ip_list") || len(triggers) != 0 {
					t.Fatalf("无效名单未被拒绝：%v %v", triggers, err)
				}
				return
			}
			if err != nil || len(triggers) != 1 {
				t.Fatalf("未能解析触发器：%v %v", triggers, err)
			}
			got, err := json.Marshal(triggers[0]["webhook_condition"])
			if err != nil || string(got) != tc.want {
				t.Fatalf("期望 %s，实际 %s：%v", tc.want, got, err)
			}
		})
	}
}

func TestParseDeploymentDocumentsMissingFile(t *testing.T) {
	roles, adminID, err := parseRolesDocument(filepath.Join(t.TempDir(), "missing.md"))
	if err != nil || len(roles) != 0 || adminID != "" {
		t.Fatalf("缺失文档应返回空结果：roles=%#v admin=%s err=%v", roles, adminID, err)
	}
}
