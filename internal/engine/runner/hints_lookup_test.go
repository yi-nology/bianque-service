package runner

import (
	"testing"

	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
)

// TestHintsForBareNameLookup 键形态判据钉（批671 回归实弹）：Pool.Hints 的 map
// 键是 MCP server 声明的**裸名**（catalog 入表用 e.tool.Name），而宿主侧拿到的
// 工具名是 qualifiedName 的**暴露名**（server.裸名）——按暴露名直查恒 MISS ⇒
// ReadOnly/并发档注解整体失效（线上形态：ask-ops.run_readonly_command 被动词
// 启发式误拒 mutating_tool_guard）。助手必须按裸名命中。
func TestHintsForBareNameLookup(t *testing.T) {
	hints := map[string]agentkitmcp.ToolHints{
		"run_readonly_command": {ReadOnly: true, Idempotent: true}, // server 侧裸名键
		"run_approved_command": {},                                 // 变更面：无只读注解
	}
	// 暴露名入参必须命中裸名键（豁免面/并发档的数据源）。
	h := hintsFor(hints, "ask-ops.run_readonly_command")
	if !h.ReadOnly {
		t.Fatal("暴露名查找必须按裸名命中（ReadOnly 应 true）——回退即批671 误拒复发")
	}
	if !h.ConcurrentSafe() {
		t.Fatal("裸名命中后并发档应可派生（ReadOnly+Idempotent）")
	}
	// 变更面工具：无注解 ⇒ ok=true 但 ReadOnly=false（审计门照判变更）。
	h2, ok := hintsForOk(hints, "ask-ops.run_approved_command")
	if !ok || h2.ReadOnly {
		t.Fatalf("无注解工具应命中零值 hints（ok=true, ReadOnly=false），got ok=%v ro=%v", ok, h2.ReadOnly)
	}
	// 目录外工具：未命中 ⇒ ok=false（toolsForServer 的豁免分支不误开）。
	if _, ok := hintsForOk(hints, "other.server.zzz"); ok {
		t.Fatal("目录外工具不得命中")
	}
	// 反向证伪：暴露名直查恒 MISS（钉住「为什么必须走助手」的事实）。
	if _, ok := hints["ask-ops.run_readonly_command"]; ok {
		t.Fatal("暴露名不应作为 hints 键存在（否则本钉失证）")
	}
}
