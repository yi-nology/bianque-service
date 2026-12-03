// MCP 工具面装配与工具名判据（批次四百五十五）。
//
// ⭐ 判据钉的是**这次上游破坏性变更的下游适配面**：
//
//	· mcpkit v0.9.0 起「空 allow = 不授予任何工具」⇒ 编排意图面（空 = 全部）
//	  必须**显式**翻译，否则专家包 allow 为空 ⇒ 工具面全空；
//	· 工具**暴露名**带 server 命名空间 ⇒ 「认某工具」的判据必须兼容两种形态。
package mcpclient

import "testing"

func TestToolSpecFor空allow显式全给(t *testing.T) {
	// ⭐ 这是本次破面的核心：编排意图面「空 = 全部」必须翻译成显式 AllowAll。
	spec := ToolSpecFor("ask-ops", nil)
	if !spec.AllowAll {
		t.Fatal("空 allow 必须翻译成 AllowAll（否则 mcpkit v0.9.0 缺省拒绝 ⇒ 工具面全空）")
	}
	if spec.Server != "ask-ops" {
		t.Fatalf("server 透传错：%q", spec.Server)
	}
}

func TestToolSpecFor非空allow按名取(t *testing.T) {
	spec := ToolSpecFor("ask-ops", []string{"probe_host"})
	if spec.AllowAll {
		t.Fatal("非空 allow 不应置 AllowAll（否则白名单被忽略 ⇒ 破坏性工具被授予）")
	}
	if len(spec.Allow) != 1 || spec.Allow[0] != "probe_host" {
		t.Fatalf("allow 透传错：%v", spec.Allow)
	}
}

func TestToolSpecAllFor显式全给(t *testing.T) {
	spec := ToolSpecAllFor("ask-ops")
	if !spec.AllowAll {
		t.Fatal("探测/自检面必须显式 AllowAll（否则会把「没工具」误判成「server 坏了」）")
	}
	if len(spec.Allow) != 0 {
		t.Fatalf("全给面不应带 allow 列表：%v", spec.Allow)
	}
}

func TestToolNameMatches兼容暴露名与裸名(t *testing.T) {
	cases := []struct {
		exposed string
		raw     string
		want    bool
	}{
		{"ask-ops.get_performance_snapshot", "get_performance_snapshot", true},
		{"get_performance_snapshot", "get_performance_snapshot", true},
		{"terminal-assistant.file_manager", "file_manager", true},
		{"ask-ops.probe_host", "probe_credential", false},
		{"", "file_manager", false},
		{"file_manager", "", false},
	}
	for _, c := range cases {
		if got := ToolNameMatches(c.exposed, c.raw); got != c.want {
			t.Fatalf("ToolNameMatches(%q,%q) = %v，期望 %v", c.exposed, c.raw, got, c.want)
		}
	}
}
