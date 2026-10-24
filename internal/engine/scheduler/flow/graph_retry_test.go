package flow

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/agent-harness/protocol"
)

// ─────────────────────────────────────────────────────────────────────────────
// 节点级重试判据（批次四百二十二）
//
// ⭐ 退避是「等多久」的**时间**——若只能在执行器里等真实时间，判据就只能靠
// 「等 500ms 看是否等了 1s」⇒ 慢且脆。故退避计算抽成**纯函数**（graphBackoff），
// 判据直接断言「第 n 次重试等了 base×2^n」。
//
// ⭐ 第二个判据：**重试不吞上一轮的未解析变量留痕**——首轮失败时发现「模板引用了
// 不存在的变量」是最值钱的线索；若被后一轮覆盖 ⇒ 重试成功后这条线索永久丢失
//（用户看到「跑通了」却不知道模板本来写错过）。

// TestGraphBackoffIsExponential：退避是**指数**（spec §5.4 声明），不是固定值。
func TestGraphBackoffIsExponential(t *testing.T) {
	const base = 500
	want := []time.Duration{
		500 * time.Millisecond,  // 第 1 次重试
		1000 * time.Millisecond, // 第 2 次
		2000 * time.Millisecond, // 第 3 次
		4000 * time.Millisecond, // 第 4 次
	}
	for attempt, w := range want {
		if got := graphBackoff(base, attempt); got != w {
			t.Fatalf("第 %d 次重试的退避应是 %v（指数），实际 %v", attempt+1, w, got)
		}
	}
	// 固定退避（修复前的形态）会让第 2 次仍是 500ms ⇒ 上面第 2 条即红。
}

// TestGraphBackoffEdgeCases：边界不炸（0 退避=不等待；负 attempt 不 panic）。
func TestGraphBackoffEdgeCases(t *testing.T) {
	if got := graphBackoff(0, 0); got != 0 {
		t.Fatalf("base=0 应不等待，实际 %v", got)
	}
	if got := graphBackoff(-1, 2); got != 0 {
		t.Fatalf("负 base 应不等待，实际 %v", got)
	}
	if got := graphBackoff(500, -1); got != 0 {
		t.Fatalf("负 attempt 应返回 0，实际 %v", got)
	}
	// 极大 attempt 不得溢出成负值（纯函数不假设调用方）。
	if got := graphBackoff(1000, 40); got <= 0 {
		t.Fatalf("极大 attempt 不应溢出为非正值，实际 %v", got)
	}
}

// TestRetryKeepsUnresolvedVars：重试**不吞**上一轮的未解析变量留痕。
func TestRetryKeepsUnresolvedVars(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			{ID: "n1", Type: agents.GraphNodeAgent, Agent: "specialists/io-analysis", Instruction: "看 {{n1.output.nonexistent}}"},
		},
	}
	f := newGraphFixture(t, g)
	// 假执行器：第一次报未解析变量 + 瞬态失败；第二次成功。
	calls := 0
	runner := func(ctx context.Context, sess *model.Session, topID *uint64,
		nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, wave int, hasFailEdge bool) graphNodeOutcome {
		calls++
		if calls == 1 {
			return graphNodeOutcome{nodeID: node.ID, status: "failed", err: &transientErr{msg: "瞬态"},
				unresolved: []string{"n1.output.nonexistent"}}
		}
		return graphNodeOutcome{nodeID: node.ID, status: "succeeded"}
	}
	node := g.Nodes[0]
	node.Retry = &agents.GraphRetry{MaxAttempts: 2}
	vars := newGraphVars()
	out := f.engine.graphRunWithRetry(context.Background(), f.sess, nil,
		&contract.ChainRunState{ChainSlug: "workflow/custom/t", Input: "x", Graph: true}, &node, nil, vars, runner, 1, false)
	if out.status != "succeeded" {
		t.Fatalf("重试后应成功，实际 %v", out.status)
	}
	if calls != 2 {
		t.Fatalf("应重试一次（首次瞬态失败 ⇒ 共 2 次调用），实际 %d 次", calls)
	}
	if len(out.unresolved) == 0 {
		t.Fatal("重试成功后，首轮的未解析变量留痕被吞了（用户看不到模板本来写错过）")
	}
	if out.unresolved[0] != "n1.output.nonexistent" {
		t.Fatalf("未解析变量留痕应保留原值，实际 %v", out.unresolved)
	}
}
