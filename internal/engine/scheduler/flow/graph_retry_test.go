package flow

import (
	"context"
	"testing"
	"time"

	"github.com/yi-nology/agent-harness/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ─────────────────────────────────────────────────────────────────────────────
// 节点级重试判据（批次四百二十二；退避判据于批次四百三十九**改口径**）
//
// ⚠️ **口径变更（批次四百三十九）**：退避骨架**收编到 oekit/concurrency/retry**
// ⇒ 手搓的纯函数 `graphBackoff` 被删 ⇒ 原来两条「断言纯函数精确值」的判据
// （TestGraphBackoffIsExponential / TestGraphBackoffEdgeCases）**随之失效**。
// ⇒ 换成了**测真实时间区间**的三条（指数 / 封顶 / 抖动有界 / 基数 0 不等待）。
// 为什么改口径是可接受的：纯函数当初被造出来是为了「让判据能直接断言口径」
// （免得只能靠等真实时间）；而**上游把退避算成不可导出的内部函数** ⇒ 仓内不再有
// 纯函数把手 ⇒ 只能测可观测的时间。代价是判据从「精确值」变「区间」——
// 靠**下界严格**（抖动只会让等待更久 ⇒ 下界是硬约束）与**上界留足余量**保持牙齿。
//
// ⭐ 第二个判据（未变）：**重试不吞上一轮的未解析变量留痕**——首轮失败时发现「模板引用了
// 不存在的变量」是最值钱的线索；若被后一轮覆盖 ⇒ 重试成功后这条线索永久丢失
//（用户看到「跑通了」却不知道模板本来写错过）。

// graphRetryElapsed 跑一次带重试的节点执行，返回**实际耗时**。
//
// 假执行器：前 n-1 次报瞬态失败，第 n 次成功 ⇒ 产生 n-1 次退避等待。
func graphRetryElapsed(t *testing.T, attempts int, backoffMS int) time.Duration {
	t.Helper()
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{{ID: "n1", Type: agents.GraphNodeAgent, Agent: "specialists/io-analysis"}},
	}
	f := newGraphFixture(t, g)
	calls := 0
	runner := func(ctx context.Context, sess *model.Session, topID *uint64,
		nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, wave int, hasFailEdge bool) graphNodeOutcome {
		calls++
		if calls < attempts {
			return graphNodeOutcome{nodeID: node.ID, status: "failed", err: &transientErr{msg: "瞬态"}}
		}
		return graphNodeOutcome{nodeID: node.ID, status: "succeeded"}
	}
	node := g.Nodes[0]
	node.Retry = &agents.GraphRetry{MaxAttempts: attempts, BackoffMS: backoffMS}
	start := time.Now()
	out := f.engine.graphRunWithRetry(context.Background(), f.sess, nil,
		&contract.ChainRunState{ChainSlug: "workflow/custom/t", Input: "x", Graph: true}, &node, nil, newGraphVars(), runner, 1, false)
	if out.status != "succeeded" {
		t.Fatalf("重试后应成功，实际 %v", out.status)
	}
	if calls != attempts {
		t.Fatalf("应调用 %d 次，实际 %d 次", attempts, calls)
	}
	return time.Since(start)
}

// TestGraphNodeBackoffIsExponential：退避是**指数**（spec §5.4 声明），不是固定值。
//
// ⭐ 用**下界**卡牙齿：指数序列 base+2base+4base 的**下界**是硬约束（抖动只会让
// 等待更久）⇒ 固定间隔（3×base）与线性（6×base）都够不到下界 ⇒ 必红。
func TestGraphNodeBackoffIsExponential(t *testing.T) {
	const base = 50
	// 4 次尝试 ⇒ 3 次等待 ⇒ 指数序列 50+100+200 = 350ms。
	want := time.Duration(base+2*base+4*base) * time.Millisecond
	got := graphRetryElapsed(t, 4, base)
	if got < want {
		t.Fatalf("3 次退避的合计应 ≥ %v（指数序列 50+100+200），实际 %v（固定/线性退避都够不到这个下界）", want, got)
	}
	// 上界：抖动 ≤1.25 倍 + 调度余量。2 倍大的实现（700ms）必须够不到 ⇒ 有牙齿。
	if max := want*125/100 + 120*time.Millisecond; got > max {
		t.Fatalf("3 次退避的合计应 ≤ %v（指数×1.25 抖动 + 余量），实际 %v", max, got)
	}
}

// TestGraphNodeBackoffMaxDelayCaps：单次退避**封顶**生效（graphRetryMaxDelay）。
//
// ⭐ 这条钉的是「`backoff_ms` 写大了也不会把链挂住」——封顶是**运行时**的
// （不拒收存量模板）⇒ 用降低后的封顶值在毫秒级验证。
func TestGraphNodeBackoffMaxDelayCaps(t *testing.T) {
	orig := graphRetryMaxDelay
	graphRetryMaxDelay = 60 * time.Millisecond
	defer func() { graphRetryMaxDelay = orig }()
	// 基数 500ms 但封顶 60ms ⇒ 实际只等 ~60ms（未封顶则等 500ms）。
	got := graphRetryElapsed(t, 2, 500)
	if got > 250*time.Millisecond {
		t.Fatalf("单次退避应被封顶到 60ms 档（实际 %v）——封顶没生效，链会被大基数退避挂住", got)
	}
}

// TestGraphNodeBackoffJitterBounded：抖动**有界**（比例抖动 ≤1.25 倍）。
//
// ⭐ 抖动是「让重试错开」的手段，不是「让等待不可判定」——有界才能断言区间。
func TestGraphNodeBackoffJitterBounded(t *testing.T) {
	const base = 100
	got := graphRetryElapsed(t, 2, base)
	if got < time.Duration(base)*time.Millisecond {
		t.Fatalf("1 次退避应 ≥ %vms（基数），实际 %v", base, got)
	}
	if max := time.Duration(base)*125/100*time.Millisecond + 80*time.Millisecond; got > max {
		t.Fatalf("1 次退避应 ≤ %v（基数×1.25 抖动 + 余量），实际 %v", max, got)
	}
}

// TestGraphNodeBackoffZeroBaseNoWait：退避基数 0 ⇒ **不等待**（缺省语义）。
func TestGraphNodeBackoffZeroBaseNoWait(t *testing.T) {
	got := graphRetryElapsed(t, 3, 0)
	if got > 100*time.Millisecond {
		t.Fatalf("退避基数为 0 时不应等待，实际耗时 %v", got)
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
