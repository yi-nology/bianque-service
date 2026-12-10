// trace_text.go — trace 正文的**宿主脱敏/截断面**（批次五百九十三）。
//
// # 为什么这两件事仍留在宿主
//
// generation span 的发射端已上游化（oagentkit/llm v0.27.0 的
// obsx.NewOTelGenerationHandler，issue #216）：四路回调、流式排空、Langfuse 词表
// 都在上游。但**脱敏实现必须留在宿主**——它依赖 guardx/logredact（值模式）与
// kernel/pii（PII 面），上游不引宿主 PII 库，改用 GenTraceOptions.Sanitize 注入。
//
// trace 的其他 span 出口（flow/observe.go 的工具参数/结果）也用这一份：
// 「trace 正文必须先脱敏、超限截断要留痕」这条纪律只有一个实现。
package llm

import (
	"strconv"
	"unicode/utf8"

	"github.com/oagentkit/guardx/logredact"
	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/pkg/pii"
)

// SanitizeTraceText 永久留存面正文脱敏（logredact 值模式 → PII）。
//
// 顺序按仓内既有纪律（webhook_svc.go 同款）：先值形态（password=xxx 等），
// 再 PII（手机号/证件/邮箱）。SurfaceOutput 的理由：trace store 与审计链同级
// （永久留存 + 可外发 SIEM），不是「进模型前的输入」也不是「工具返回」面。
func SanitizeTraceText(s string) string {
	if s == "" {
		return ""
	}
	s = logredact.Redact(s)
	out, _ := pii.Apply(pii.SurfaceOutput, s)
	return out
}

// TruncateTraceText 按 rune 截断并留痕（max ≤0 不截断）。
//
// 截断事实写在尾部（…[truncated N chars]）——静默丢尾会让「内容就这么长」与
// 「被截了」不可区分。
func TruncateTraceText(s string, max int) string {
	if max <= 0 {
		return s
	}
	n := utf8.RuneCountInString(s)
	if n <= max {
		return s
	}
	out, _ := textutil.TruncRunes(s, max)
	return out + "…[truncated " + strconv.Itoa(n-max) + " chars]"
}
