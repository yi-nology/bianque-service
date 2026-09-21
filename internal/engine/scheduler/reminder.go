package scheduler

import (
	"regexp"
	"strings"
)

// system-reminder 统一注入通道（批次三十六，对标 ZCode core/system-reminder/source.ts
// 的防伪三件套，取扁鹊简版）：所有「系统写给模型的带外提示」经同一包裹函数进 prompt——
// (1) source 元数据声明来源，模型可区分系统注入与用户输入；(2) body 内伪造的
// <system-reminder> 标签（含大小写/空白变体）统一转义，杜绝嵌套包裹越权；
// (3) 只用于 LLM 面（flowInput/dialogueHistory），时间线等用户可见面保持原文不带标签。
//
// 纪律：包裹体的 body 来自用户输入/工具产出/历史结论等不可信内容时，必须经本函数
// 转义后再进 prompt——告警 webhook 文本、目标机命令输出都是提示注入的现实入口。

var reminderTagRe = regexp.MustCompile(`(?i)<\s*/?\s*system-reminder`)

// sanitizeReminderBody 转义 body 内伪造的 system-reminder 标签（< → &lt;，保留其余
// 原文）。包裹前调用；包裹函数自身不会再产出可被二次解析的嵌套结构。
func sanitizeReminderBody(body string) string {
	return reminderTagRe.ReplaceAllStringFunc(body, func(m string) string {
		return strings.Replace(m, "<", "&lt;", 1)
	})
}

// SystemReminder 以统一通道包裹系统注入（ZCode 形态：<system-reminder source="…">）。
func SystemReminder(source, body string) string {
	var b strings.Builder
	b.WriteString(`<system-reminder source="`)
	b.WriteString(sanitizeReminderBody(source))
	b.WriteString(`">` + "\n")
	b.WriteString(sanitizeReminderBody(strings.TrimSpace(body)))
	b.WriteString("\n</system-reminder>")
	return b.String()
}
