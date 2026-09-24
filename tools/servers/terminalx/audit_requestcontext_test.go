package terminalx

import (
	"strings"
	"testing"
	"time"
)

// TestAuditLineRequestContext 批次五十六 B：RequestContext 非空时行尾追加
// request_context 字段；nil 时行格式与 Python 基线一致（无该字段，error_code
// 同样缺席）。
func TestAuditLineRequestContext(t *testing.T) {
	ts := time.Date(2026, 9, 25, 4, 0, 0, 0, time.UTC)
	orig := auditNow
	auditNow = func() time.Time { return ts }
	t.Cleanup(func() { auditNow = orig })

	base := AuditOp{Host: "h1", Tool: "shell_execute", Command: "uptime", Confirmed: true}
	line := auditLine(base)
	if strings.Contains(line, "request_context") {
		t.Fatalf("无 RequestContext 不应渲染该字段: %s", line)
	}
	if !strings.Contains(line, `"ts": "2026-09-25T04:00:00+00:00"`) {
		t.Fatalf("基线字段缺失: %s", line)
	}

	withMeta := base
	withMeta.RequestContext = map[string]string{
		"com.bianque/session_id": "s1",
		"com.bianque/caller":     "expert-a",
	}
	line2 := auditLine(withMeta)
	if !strings.Contains(line2, `"request_context": {"com.bianque/caller":"expert-a","com.bianque/session_id":"s1"}`) {
		t.Fatalf("request_context 未渲染或键序异常: %s", line2)
	}
	// 尾追加语义：带上下文的行以基线行（去尾大括号）为前缀——error_code 同款扩展形态
	if prefix := strings.TrimSuffix(line, "}"); !strings.HasPrefix(line2, prefix) {
		t.Fatalf("request_context 应为尾追加字段：\nbase=%s\nmeta=%s", line, line2)
	}
}
