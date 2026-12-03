// trace_text_test.go — 宿主脱敏/截断面（generation 发射端已上游化，见
// obsx.NewOTelGenerationHandler；本文件只钉宿主注入的那个 Sanitize 实现）。
package llm

import (
	"strings"
	"testing"
)

// TestSanitizeTraceText 永久留存面：凭证/PII 打码。
func TestSanitizeTraceText(t *testing.T) {
	got := SanitizeTraceText("手机号 13800138000，password=hunter2")
	if strings.Contains(got, "hunter2") {
		t.Fatalf("凭据未脱敏: %s", got)
	}
	if strings.Contains(got, "13800138000") {
		t.Fatalf("手机号未脱敏: %s", got)
	}
	if SanitizeTraceText("") != "" {
		t.Fatal("空串应原样返回空串")
	}
}

// TestTruncateTraceText 按 rune 截断且留痕（中文不被按字节砍）。
func TestTruncateTraceText(t *testing.T) {
	long := strings.Repeat("长文本", 10) // 30 rune
	got := TruncateTraceText(long, 10)
	if !strings.HasPrefix(got, "长文本长文本长文本长") {
		t.Fatalf("按 rune 截断错误: %s", got)
	}
	if !strings.Contains(got, "truncated 20 chars") {
		t.Fatalf("截断未留痕: %s", got)
	}
	if TruncateTraceText("短", 10) != "短" {
		t.Fatal("未超限不该改动")
	}
	if TruncateTraceText("任意", 0) != "任意" {
		t.Fatal("max<=0 表示不截断")
	}
}
