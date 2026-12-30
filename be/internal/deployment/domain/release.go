package domain

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrReleaseSubmitted = errors.New("发布申请已提交，本次部署已结束。请在妙搭后台查看审批进度和最终上线结果。")
var ErrAwaitingResult = errors.New("发布结果尚未确认，请稍后查询同一次发布")

// SetApplyReason 让旧任务和 API 客户端也能使用与确认页面相同的默认理由。
func (j *Job) SetApplyReason(reason string) error {
	// 创意应用的发布请求必须省略理由。
	if j.Source.Type == "html" {
		j.ApplyReason = ""
		return nil
	}
	if reason == "" {
		name := strings.Join(strings.FieldsFunc(j.Name, func(r rune) bool {
			return unicode.IsSpace(r) || invalidReasonRune(r)
		}), " ")
		// 异常的旧名称不应阻止已有任务恢复。
		if name == "" || utf8.RuneCountInString(name) > 100 {
			name = "目标应用"
		}
		purpose := "启用新应用"
		if j.Overwrite != nil {
			purpose = "更新现有应用"
		}
		reason = "申请将「" + name + "」的安装包版本发布到生产环境，用于" + purpose + "。"
	}
	// 不改变用户确认的文本，拒绝空白、多行及不可见控制字符。
	if strings.TrimSpace(reason) == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 1000 ||
		strings.IndexFunc(reason, invalidReasonRune) >= 0 {
		return errors.New("发布申请理由须为非空单行文本，最多 1000 个字符，不能包含控制字符")
	}
	j.ApplyReason = reason
	return nil
}

func invalidReasonRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}
