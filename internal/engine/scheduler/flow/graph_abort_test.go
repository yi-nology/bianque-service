package flow

import (
	"strings"
	"testing"
)

// ─────────────────────────────────────────────────────────────────────────────
// 终止归因保真判据（批次四百三十六）
//
// # 缺陷
//
// 人工闸门驳回/超时、预置处置被驳回时，节点执行器会写**带语义**的终止原因
// （「人工闸门驳回，链终止（余下节点未执行）」）；但**错误策略派发**随后用**泛化**的
// 策略文案（`节点 X 失败并按 on_error=terminate 终止`）**覆盖**它
// ⇒ 终报里的「【链终止】」说的是「节点失败」，而真实原因是「审批被驳回」
// ⇒ **归因错**（用户按「节点失败」去查，查不到真正的原因）。
//
// ⭐ 判据直接测**生产用的纯函数** `graphAbortReason`（不是自己复刻一份逻辑——
// 复刻的话改生产代码它不会红 ⇒ 假绿）。
func TestGraphAbortReasonKeepsHumanSemantics(t *testing.T) {
	const human = "人工闸门驳回，链终止（余下节点未执行）"
	const policy = "节点 n1 失败并按 on_error=terminate 终止：假错误"

	got := graphAbortReason(human, policy)
	// ⭐ 必须保留**人工语义**那条。
	if !strings.Contains(got, "人工闸门驳回") {
		t.Fatalf("终止原因应保留人工语义，实际: %q", got)
	}
	// ⭐ 泛化文案**不得**顶掉它。
	if strings.Contains(got, "on_error=terminate") {
		t.Fatalf("泛化策略文案不应覆盖人工语义原因，实际: %q", got)
	}
}

// TestGraphAbortReasonFallsBackToPolicy：没有更具体原因时，用策略文案兜底
// （终止不能没有原因）。
func TestGraphAbortReasonFallsBackToPolicy(t *testing.T) {
	const policy = "节点 n1 失败并按 on_error=terminate 终止：假错误"
	got := graphAbortReason("", policy)
	if got != policy {
		t.Fatalf("无更具体原因时应回落到策略文案，实际: %q", got)
	}
}
