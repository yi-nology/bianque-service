package flow

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// ─────────────────────────────────────────────────────────────────────────────
// 节点级重试判据（批次四百二十二；批次四百三十九改口径为墙钟区间；批次四百八十再改：
// **装配语义确定性钉 + 墙钟只留宽松积分界**）
//
// ⚠️ **口径变更二（批次四百八十，全量并发假红实弹）**：TestGraphNodeBackoffIsExponential
// 在并行满载下假红——墙钟上界余量 120ms 不够（三次 sleep 的调度噪声在满载下可超）。
// 根治：批次四百三十九判「收编后仓内无纯函数把手 ⇒ 只能测墙钟」**漏了一把把手**——
// Config 装配（Exponential/JitterRatio/MaxDelay/Delay）就在仓内（graphRetryConfig，
// 本批提取）。判据面分两层：
//   - **装配语义**（仓内责任面）→ TestGraphRetryConfigSemantics 确定性断言（零抖动、
//     零负载敏感，变异立红）；
//   - **墙钟积分界**（集成 sanity：退避真的在等）→ 下界严格（负载免疫：抖动/负载只会
//     让实测更久）+ 上界放到「2 倍大实现的最小值」之下（变异仍必红，噪声预算翻倍）。
//
// ⚠️ **口径变更一（批次四百三十九）**：退避骨架**收编到 oekit/concurrency/retry**
// ⇒ 手搓的纯函数 `graphBackoff` 被删 ⇒ 原来两条「断言纯函数精确值」的判据
// （TestGraphBackoffIsExponential / TestGraphBackoffEdgeCases）**随之失效**。
// ⇒ 换成了**测真实时间区间**的三条（指数 / 封顶 / 抖动有界 / 基数 0 不等待）。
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

// TestGraphRetryConfigSemantics 退避**装配语义**（确定性，批次四百八十）：指数、
// 基数、抖动比例、封顶全部从 Config 派生——零墙钟、零负载敏感。
//
// ⭐ 变异牙齿：把 Exponential 改 false / JitterRatio 改值 / MaxDelay 删掉 ⇒ 本条
// **立红**（不需要等任何时间）。
func TestGraphRetryConfigSemantics(t *testing.T) {
	cfg := graphRetryConfig(4, 50)
	if !cfg.Exponential {
		t.Fatal("退避必须是指数（spec §5.4）——Exponential=false 会让序列退化成固定间隔")
	}
	if cfg.Delay != 50*time.Millisecond {
		t.Fatalf("退避基数应透传 backoff_ms，实际 %v", cfg.Delay)
	}
	if cfg.Attempts != 4 {
		t.Fatalf("尝试次数应透传 max_attempts，实际 %d", cfg.Attempts)
	}
	if cfg.JitterRatio != graphRetryJitterRatio {
		t.Fatalf("抖动比例应与 llm 层同口径 %v，实际 %v", graphRetryJitterRatio, cfg.JitterRatio)
	}
	if cfg.MaxDelay != graphRetryMaxDelay {
		t.Fatalf("单次退避封顶应钉 %v（大基数挂链防线，批次四百三十九），实际 %v", graphRetryMaxDelay, cfg.MaxDelay)
	}
}

// TestGraphNodeBackoffIsExponential：退避是**指数**（spec §5.4 声明），不是固定值。
//
// ⭐ 装配语义已由 TestGraphRetryConfigSemantics 确定性钉住；本条是**集成积分界**：
// 证明确实按装配在等（不是空转）。下界严格（负载免疫）；上界放到 2 倍大实现的
// 最小值（700ms）之下——变异（基数 ×4 ⇒ 序列 700ms 起）仍必红，而正确实现的
// 噪声预算从 120ms 提到 212ms（批 480 假红实弹：满载下 120ms 不够）。
func TestGraphNodeBackoffIsExponential(t *testing.T) {
	const base = 50
	// 4 次尝试 ⇒ 3 次等待 ⇒ 指数序列 50+100+200 = 350ms。
	want := time.Duration(base+2*base+4*base) * time.Millisecond
	got := graphRetryElapsed(t, 4, base)
	if got < want {
		t.Fatalf("3 次退避的合计应 ≥ %v（指数序列 50+100+200），实际 %v（固定/线性退避都够不到这个下界）", want, got)
	}
	// 上界：正确实现最大 350×1.25=437.5ms；2 倍大实现 ≥700ms。卡 650ms 分隔两者。
	if max := want*2 - 50*time.Millisecond; got > max {
		t.Fatalf("3 次退避的合计应 ≤ %v（2 倍大实现 ≥700ms 必红；正确实现 437.5ms+负载余量），实际 %v", max, got)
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
// ⭐ 抖动的**装配值**（ratio=0.25）已由 TestGraphRetryConfigSemantics 确定性钉住；
// 本条只留积分界：下界=基数（硬），上界 210ms——正确实现 ≤125ms，无抖动实现
// 恰好 100ms 也过，翻倍抖动（ratio≥1.0 ⇒ ≥200ms 必红。上界 210 留 10ms 缝：
// 翻倍抖动的最小实现值 200ms 仍必红，而正确实现（≤125ms）在升级后并发编译
// 的负载余量从 65ms 提到 85ms——批四百八十根治的负载免疫再补一档）。
func TestGraphNodeBackoffJitterBounded(t *testing.T) {
	const base = 100
	got := graphRetryElapsed(t, 2, base)
	if got < time.Duration(base)*time.Millisecond {
		t.Fatalf("1 次退避应 ≥ %vms（基数），实际 %v", base, got)
	}
	if max := 210 * time.Millisecond; got > max {
		t.Fatalf("1 次退避应 ≤ %v（正确实现 ≤125ms；翻倍抖动 ≥200ms 必红），实际 %v", max, got)
	}
}

// TestGraphNodeBackoffZeroBaseNoWait：退避基数 0 ⇒ **不等待**（缺省语义）。
func TestGraphNodeBackoffZeroBaseNoWait(t *testing.T) {
	got := graphRetryElapsed(t, 3, 0)
	if got > 300*time.Millisecond {
		t.Fatalf("退避基数为 0 时不应等待（300ms 是纯调度余量；真退避会显著超出），实际耗时 %v", got)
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
