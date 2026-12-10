package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"syscall"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	mcpsdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/oagentkit/guardx/toolfail"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// ─────────────────────────────────────────────────────────────────────────────
// 瞬态判定判据（批次四百三十七）
//
// ⭐ 本批修的是「**图里的 tool 节点**在 MCP 传输层瞬态失败时**不重试**」——
// 判据必须用**协议层认得出的真实错误形态**（net.Error / syscall / JSON-RPC 哨兵），
// **不得自己复刻一份判定逻辑**（自己复刻 ⇒ 改生产代码不会红 ⇒ **假绿**）。
//
// 三个通道各钉一条（它们是「判定面」的完整结构，缺一条就有一类失败漏判）：
//  1. **MCP 协议层**（本批新增的上游单源通道）：连不上 ⇒ 瞬态 ⇒ 要重试；
//     工具不存在/参数错 ⇒ 永久 ⇒ 不重试。
//  2. **链上已有 *Failure**：生产者已归类 ⇒ **以链为准**（哪怕底层是 net.Error，
//     链判永久就永久）——「链优先」是错误链纪律的核心。
//  3. **自报不可重试**：生产者否决 ⇒ 不得被协议层翻案成可重试。
//     （上游 Disposition 第 2 步专门拦这条；自己少写这一步就会把「自报永久」
//     翻成「可重试」⇒ 对永久失败死等退避。）

// dialRefused 真实形态的「MCP server 连不上」：net.OpError 包 syscall.ECONNREFUSED。
func dialRefused() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
}

// notRetryableSelf 自报「不可重试」的错误（toolfail.RetryableReporter 契约，鸭子类型）。
type notRetryableSelf struct{ err error }

func (e *notRetryableSelf) Error() string   { return e.err.Error() }
func (e *notRetryableSelf) Unwrap() error   { return e.err }
func (e *notRetryableSelf) Retryable() bool { return false }

// TestGraphTransientErrMCPProtocolLayer：MCP 协议层事实 ⇒ 瞬态/永久。
//
// ⭐ 这条是本批的**主判据**：修复前 tool 节点的传输层失败落 ClassUnknown ⇒ 判不出
// ⇒ 上面两条「连不上 ⇒ 瞬态」会红（修复后转绿）。
func TestGraphTransientErrMCPProtocolLayer(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"连不上（dial refused）", dialRefused(), true},
		{"连不上（包着 syscall）", ekiterrors.Wrapf(syscall.ECONNRESET, "工具执行失败"), true},
		{"超时（context deadline）", ekiterrors.Wrapf(context.DeadlineExceeded, "工具执行失败"), true},
		{"工具不存在（JSON-RPC 哨兵）", ekiterrors.Wrapf(mcpsdk.ErrMethodNotFound, "call"), false},
		{"参数错（JSON-RPC 哨兵）", ekiterrors.Wrapf(mcpsdk.ErrInvalidParams, "call"), false},
		{"普通错误（判不出）", errors.New("boom"), false},
	}
	for _, c := range cases {
		if got := graphTransientErr(c.err); got != c.want {
			t.Fatalf("%s：瞬态判定应=%v，实际 %v（err=%v）", c.name, c.want, got, c.err)
		}
	}
}

// TestGraphTransientErrChainWins：链上已有 *Failure ⇒ **以链为准**。
//
// ⭐ 底层是 net.Error（协议层会说「连不上」）但生产者已归类为永久 ⇒ 不得翻案。
// 这条钉住「判定面先读链」：链的判定永远优先于协议层的机械映射。
func TestGraphTransientErrChainWins(t *testing.T) {
	fail := toolfail.New(toolfail.ClassPermanent, "perm", "生产者已归类为永久").WithCause(dialRefused())
	if graphTransientErr(fail) {
		t.Fatalf("链上已归类为永久的错误不应判为瞬态（协议层不得翻案）")
	}
	// 反向：链上归类为瞬态时，即便底层是普通错误也判瞬态（链优先于一切）。
	self := toolfail.New(toolfail.ClassTransient, "trans", "生产者已归类为瞬态").WithCause(errors.New("boom"))
	if !graphTransientErr(self) {
		t.Fatalf("链上已归类为瞬态的错误应判为瞬态")
	}
}

// TestGraphTransientErrSelfReportedNotRetryable：自报「不可重试」⇒ 不得被翻案。
//
// ⭐ 上游 Disposition 的第 2 步专门拦这条：自报否决的失败不得回落到协议层映射。
// 少这一步 ⇒ 「自报永久 + 底层 net.Error」会被翻成可重试 ⇒ 对永久失败死等退避。
func TestGraphTransientErrSelfReportedNotRetryable(t *testing.T) {
	if graphTransientErr(&notRetryableSelf{err: dialRefused()}) {
		t.Fatalf("自报不可重试的错误不应判为瞬态（协议层不得翻案）")
	}
}

// TestGraphNodeRetriesMCPTransportFailure：**端到端**——tool 节点传输层瞬态失败会重试。
//
// ⭐ 这是本批的**行为面**判据：只验纯函数不够（纯函数对了不等于重试循环真的重试）。
// 修复前：传输层失败 → 判不出瞬态 → 只跑一次 ⇒ calls==1 ⇒ 红。
func TestGraphNodeRetriesMCPTransportFailure(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			{ID: "n1", Type: agents.GraphNodeTool, Tool: "k8sops/get_pods"},
		},
	}
	f := newGraphFixture(t, g)
	calls := 0
	runner := func(ctx context.Context, sess *model.Session, topID *uint64,
		nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, wave int, hasFailEdge bool) graphNodeOutcome {
		calls++
		if calls == 1 {
			// 真实形态：MCP 传输层连不上（net.OpError 包 ECONNREFUSED）。
			return graphNodeOutcome{nodeID: node.ID, status: "failed", err: dialRefused()}
		}
		return graphNodeOutcome{nodeID: node.ID, status: "succeeded"}
	}
	node := g.Nodes[0]
	node.Retry = &agents.GraphRetry{MaxAttempts: 2}
	out := f.engine.graphRunWithRetry(context.Background(), f.sess, nil,
		&contract.ChainRunState{ChainSlug: "workflow/custom/t", Input: "x", Graph: true}, &node, nil, newGraphVars(), runner, 1, false)
	if out.status != "succeeded" {
		t.Fatalf("传输层瞬态失败后重试应成功，实际 %v", out.status)
	}
	if calls != 2 {
		t.Fatalf("传输层瞬态失败应重试一次（首次失败 ⇒ 共 2 次调用），实际 %d 次", calls)
	}
}

// TestGraphNodeDoesNotRetryPermanent：**端到端**——永久失败不重试（不白等退避）。
//
// ⭐ 与上一条成对：只有「该重试的重试」没有牙齿——「不该重试的也重试」同样要钉。
func TestGraphNodeDoesNotRetryPermanent(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			{ID: "n1", Type: agents.GraphNodeTool, Tool: "k8sops/get_pods"},
		},
	}
	f := newGraphFixture(t, g)
	calls := 0
	runner := func(ctx context.Context, sess *model.Session, topID *uint64,
		nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, wave int, hasFailEdge bool) graphNodeOutcome {
		calls++
		// 真实形态：工具不存在（JSON-RPC 哨兵）⇒ 永久。
		return graphNodeOutcome{nodeID: node.ID, status: "failed", err: ekiterrors.Wrapf(mcpsdk.ErrMethodNotFound, "call")}
	}
	node := g.Nodes[0]
	node.Retry = &agents.GraphRetry{MaxAttempts: 3}
	out := f.engine.graphRunWithRetry(context.Background(), f.sess, nil,
		&contract.ChainRunState{ChainSlug: "workflow/custom/t", Input: "x", Graph: true}, &node, nil, newGraphVars(), runner, 1, false)
	if out.status != "failed" {
		t.Fatalf("永久失败应保持 failed，实际 %v", out.status)
	}
	if calls != 1 {
		t.Fatalf("永久失败不应重试（白等退避），实际调用 %d 次", calls)
	}
}

// TestGraphNodeRetryableByType：**只读**节点才允许节点级重试（闸门）。
//
// ⭐ 治理面（approval/execute）重跑 = 重复提审 ⇒ 违反 spec §6.4「不改审批治理语义」。
func TestGraphNodeRetryableByType(t *testing.T) {
	cases := []struct {
		typ  string
		want bool
	}{
		{agents.GraphNodeAgent, true},
		{agents.GraphNodeTool, true},
		{agents.GraphNodeCondition, false},
		{agents.GraphNodeApproval, false},
		{agents.GraphNodeNotify, false},
		{agents.GraphNodeExecute, false},
	}
	for _, c := range cases {
		node := &agents.GraphNode{ID: "n1", Type: c.typ}
		if got := graphNodeRetryable(node); got != c.want {
			t.Fatalf("节点类型 %s 的可重试性应=%v，实际 %v", c.typ, c.want, got)
		}
	}
}

// TestGraphExecuteNodeNotRetried：**端到端**——execute 节点即便错误是瞬态也不重试。
//
// ⭐ 这是**安全性质**：execute 重跑 = 重复提审（治理面副作用）⇒ 瞬态判定再准也不能
// 越过这道闸。与「该重试的重试」成对：闸门与瞬态判定是两道独立的闸。
func TestGraphExecuteNodeNotRetried(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			{ID: "n1", Type: agents.GraphNodeExecute, Steps: []string{"kubectl get pods"}},
		},
	}
	f := newGraphFixture(t, g)
	calls := 0
	runner := func(ctx context.Context, sess *model.Session, topID *uint64,
		nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, wave int, hasFailEdge bool) graphNodeOutcome {
		calls++
		// 真实形态的瞬态（提审时网络抖了一下）——但治理面不重跑。
		return graphNodeOutcome{nodeID: node.ID, status: "failed", err: dialRefused()}
	}
	node := g.Nodes[0]
	node.Retry = &agents.GraphRetry{MaxAttempts: 3}
	out := f.engine.graphRunWithRetry(context.Background(), f.sess, nil,
		&contract.ChainRunState{ChainSlug: "workflow/custom/t", Input: "x", Graph: true}, &node, nil, newGraphVars(), runner, 1, false)
	if out.status != "failed" {
		t.Fatalf("execute 节点失败应保持 failed，实际 %v", out.status)
	}
	if calls != 1 {
		t.Fatalf("execute 节点不应重试（重跑=重复提审），实际调用 %d 次", calls)
	}
}

// TestGraphRetriedEventPayload：**重试事件**的载荷与条数（事件面判据）。
//
// ⭐ 为什么钉它：批次四百三十九把退避收编到上游后，事件的**发报时机**变了
// （旧实现：等完退避才发 ⇒ 8s 退避时事件晚 8s 到；新实现：在「判定要重试」时发
// ⇒ 立即可见）⇒ 事件面必须钉住，否则收编可能悄悄改掉事件语义。
//
// ⭐ 载荷里的 backoff_ms / max_delay_ms 是本轮新增的可观测面（退避基数与封顶值）——
// 用户能据此算出「这个节点最多会等多久」，不必猜。
func TestGraphRetriedEventPayload(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{{ID: "n1", Type: agents.GraphNodeAgent, Agent: "specialists/io-analysis"}},
	}
	f := newGraphFixture(t, g)
	calls := 0
	runner := func(ctx context.Context, sess *model.Session, topID *uint64,
		nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, wave int, hasFailEdge bool) graphNodeOutcome {
		calls++
		if calls == 1 {
			return graphNodeOutcome{nodeID: node.ID, status: "failed", err: dialRefused()}
		}
		return graphNodeOutcome{nodeID: node.ID, status: "succeeded"}
	}
	node := g.Nodes[0]
	node.Retry = &agents.GraphRetry{MaxAttempts: 2, BackoffMS: 40}
	f.engine.graphRunWithRetry(context.Background(), f.sess, nil,
		&contract.ChainRunState{ChainSlug: "workflow/custom/t", Input: "x", Graph: true}, &node, nil, newGraphVars(), runner, 1, false)

	var rows []model.Event
	if err := f.db.Where("type = ?", EventChainNodeRetried).Find(&rows).Error; err != nil {
		t.Fatalf("查重试事件失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("1 次重试应留 1 条 chain_node_retried 事件，实际 %d 条", len(rows))
	}
	var payload map[string]any
	if err := json.Unmarshal(rows[0].Payload, &payload); err != nil {
		t.Fatalf("事件载荷不是合法 JSON: %v", err)
	}
	if got := payload["attempt"]; got != float64(1) {
		t.Fatalf("事件 attempt 应为 1（第一次失败即重试），实际 %v", got)
	}
	if got := payload["max_attempts"]; got != float64(2) {
		t.Fatalf("事件 max_attempts 应为 2，实际 %v", got)
	}
	if got := payload["backoff_ms"]; got != float64(40) {
		t.Fatalf("事件 backoff_ms 应为配置的退避基数 40，实际 %v", got)
	}
	if _, ok := payload["max_delay_ms"]; !ok {
		t.Fatal("事件缺 max_delay_ms（单次退避封顶）——用户无法据此判断「最多等多久」")
	}
}
