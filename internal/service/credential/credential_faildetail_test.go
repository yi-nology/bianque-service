package credential

import (
	"strings"
	"testing"
)

// TestTestFailureDetail 失败根因提取：工具返回的 reason 优先（盲摘要把
// 「SSH 认证失败: ...」压成「4 个字段」——运维看到一句废话，还得自己翻日志；
// 实弹 2026-10-20 坏私钥凭证测试的根因被整个压掉）。
func TestTestFailureDetail(t *testing.T) {
	t.Run("有 reason → 原样透出", func(t *testing.T) {
		inner := map[string]any{
			"host": "web", "staged": true, "authenticated": false,
			"reason": "SSH 认证失败: ssh: unable to authenticate",
		}
		got := testFailureDetail(inner)
		if !strings.Contains(got, "SSH 认证失败") {
			t.Fatalf("got = %q, 应透出 reason 根因", got)
		}
	})
	t.Run("无 reason → 退回载荷摘要", func(t *testing.T) {
		inner := map[string]any{"ok": false, "count": 3}
		got := testFailureDetail(inner)
		if !strings.Contains(got, "ok") {
			t.Fatalf("got = %q, 应退回载荷摘要", got)
		}
	})
	t.Run("reason 为空串 → 退回载荷摘要", func(t *testing.T) {
		inner := map[string]any{"ok": false, "reason": "   "}
		got := testFailureDetail(inner)
		if strings.TrimSpace(got) == "" {
			t.Fatal("不应返回空串")
		}
		if !strings.Contains(got, "ok") {
			t.Fatalf("got = %q, 空 reason 应退回载荷摘要", got)
		}
	})
	t.Run("超长 reason → 截断但留根因", func(t *testing.T) {
		long := "SSH 认证失败: " + strings.Repeat("x", 1000)
		got := testFailureDetail(map[string]any{"reason": long})
		if len([]rune(got)) > 310 {
			t.Fatalf("截断后长度 = %d, 期望 ≤ 310", len([]rune(got)))
		}
		if !strings.Contains(got, "SSH 认证失败") {
			t.Fatalf("got = %q, 截断后仍应留根因", got)
		}
	})
}
