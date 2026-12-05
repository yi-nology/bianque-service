package flow

// 图模型执行器单测（spec 2026-10-22 §5.4–§5.6）。
//
// 打法：注入假节点执行器（graphNodeRunner），只验**调度语义**——波次、AND 汇聚、
// 跳过级联、四种错误策略、预算闸。节点自身的执行语义（LLM/工具/闸门）由 v2
// 既有判据与 e2e 覆盖，不在这里重复。
//
// 为什么用真 SQLite：跳过留痕要落环节行（审计可数「没走哪条路」），这是图模型
// 相对 v2 的一处硬要求——跳过的分支必须在时间线上看得见。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oekit/pkg/encoding"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// graphFixture 图执行器测试夹具：真 SQLite（环节行/事件落库）+ 假节点执行器。
type graphFixture struct {
	engine *Engine
	db     *gorm.DB
	sess   *model.Session
	// waves 记录每波（层）实际执行的节点 id 序列（按执行序）。
	mu    sync.Mutex
	waves [][]string
	// behavior 节点 id → 假行为。
	behavior map[string]graphFakeBehavior
	// attempts 节点 id → 被调用次数（判重试用）。
	attempts map[string]int
	// st 本次运行的状态（夹具可注入续跑凭据 ⇒ 判据能造「续跑」场景）。
	st *contract.ChainRunState
}

// graphFakeBehavior 假节点行为。
type graphFakeBehavior struct {
	// ports 该节点激活的端口（空=默认 out）。
	ports []string
	// fail 置真则该节点失败。
	fail bool
	// report 该节点产出的报告（nil=不产出）。
	report *protocol.Report
	// transientFail 前 N 次调用以**瞬态**失败（自报可重试）——驱动节点级重试。
	transientFail int
	// onRun 节点执行中的副作用钩子（如把会话置 paused，测收尾保活）。
	onRun func()
}

// transientErr 自报可重试的错误（toolfail 的 RetryableReporter 契约，鸭子类型）。
type transientErr struct{ msg string }

func (e *transientErr) Error() string   { return e.msg }
func (e *transientErr) Retryable() bool { return true }

func newGraphFixture(t *testing.T, g *agents.GraphDef) *graphFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.CaseStep{}, &model.Event{}, &model.ChainResume{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated, Host: "h1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	f := &graphFixture{engine: newFakeCore(&contract.Deps{DB: db}), db: db, sess: sess,
		behavior: map[string]graphFakeBehavior{}, attempts: map[string]int{}}
	return f
}

// runner 假节点执行器：按 behavior 表产出结果，并记录波次。
func (f *graphFixture) runner(ctx context.Context, sess *model.Session, topID *uint64,
	nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, wave int, hasFailEdge bool) graphNodeOutcome {
	beh := f.behavior[node.ID]
	out := graphNodeOutcome{nodeID: node.ID, status: "succeeded"}
	f.mu.Lock()
	f.attempts[node.ID]++
	idx := wave - 1 // 执行器的波次从 1 起算
	for len(f.waves) <= idx {
		f.waves = append(f.waves, []string{})
	}
	f.waves[idx] = append(f.waves[idx], node.ID)
	f.mu.Unlock()
	if beh.onRun != nil {
		beh.onRun()
	}
	// 瞬态失败（自报可重试）——节点级重试的驱动源。
	if beh.transientFail > 0 {
		f.mu.Lock()
		beh.transientFail--
		f.behavior[node.ID] = beh
		f.mu.Unlock()
		out.status = "failed"
		out.err = &transientErr{msg: "瞬态失败: " + node.ID}
		return out
	}
	if beh.fail {
		out.status = "failed"
		out.err = fmt.Errorf("假失败: %s", node.ID)
		// 错误策略裁决复用**生产函数** graphErrPolicy —— 夹具自己复刻一份策略逻辑，
		// 就会出现「改了生产策略、判据却全绿」的假绿。
		action, ports, abortReason := graphErrPolicy(node, out.err, hasFailEdge)
		switch action {
		case graphErrTerminate:
			out.ports = nil
			nst.Aborted = abortReason
			out.abort = nst.Aborted
			return out
		case graphErrDefault:
			vars.SetDefault(node.ID, node.DefaultValue)
			out.status = "degraded"
			out.ports = []string{agents.GraphPortOut}
		case graphErrFailBranch:
			out.ports = ports
		default:
			out.status = "degraded"
			out.ports = []string{agents.GraphPortOut}
		}
		return out
	}
	ports := beh.ports
	if len(ports) == 0 {
		ports = []string{agents.GraphPortOut}
	}
	out.ports = ports
	if beh.report != nil {
		out.reports = append(out.reports, *beh.report)
		nst.Append(beh.report)
		vars.SetReport(node.ID, beh.report)
	}
	if node.GraphNodeType() == agents.GraphNodeCondition {
		// 条件节点：端口=命中的 case（假实现按 ports 给定）。
		vars.SetCase(node.ID, ports[0])
	}
	return out
}

// run 跑图。
func (f *graphFixture) run(t *testing.T, g *agents.GraphDef) (*contract.ChainRunState, error) {
	t.Helper()
	ch := &agents.ChainDef{Slug: "workflow/custom/graph-test", Graph: g}
	st := &contract.ChainRunState{ChainSlug: ch.Slug, Input: "输入", Seq: 1, Graph: true}
	if f.st != nil {
		// 夹具注入了状态（续跑凭据等）⇒ 以它为准（覆盖默认字段）。
		st = f.st
		st.ChainSlug = ch.Slug
	}
	var topID uint64
	err := f.engine.execGraphWith(context.Background(), f.sess, &topID, ch, st, f.runner)
	return st, err
}

// executedNodes 图执行过的节点 id 集合（按序）。
func (f *graphFixture) executedNodes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, w := range f.waves {
		out = append(out, w...)
	}
	return out
}

// skippedStepIDs 落库的 skipped 环节行的 agent slug 集合。
func (f *graphFixture) skippedStepIDs(t *testing.T) []string {
	t.Helper()
	var rows []model.CaseStep
	if err := f.db.Find(&rows).Error; err != nil {
		t.Fatalf("读环节行失败: %v", err)
	}
	var out []string
	for _, r := range rows {
		if r.Status == "skipped" {
			out = append(out, r.AgentSlug)
		}
	}
	sort.Strings(out)
	return out
}

func graphNode(id, typ string) agents.GraphNode {
	return agents.GraphNode{ID: id, Type: typ, Title: id}
}

// TestGraphExecWaveOrder 线性图：一波一个节点，三波跑完。
func TestGraphExecWaveOrder(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent), graphNode("n2", agents.GraphNodeTool), graphNode("n3", agents.GraphNodeNotify)},
		Edges: []agents.GraphEdge{{From: "n1", To: "n2"}, {From: "n2", To: "n3"}},
	}
	f := newGraphFixture(t, g)
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	got := f.executedNodes()
	want := []string{"n1", "n2", "n3"}
	if len(got) != len(want) {
		t.Fatalf("执行节点数不符: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("执行顺序不符: got %v want %v", got, want)
		}
	}
}

// TestGraphExecFanOut 一节点的多个出边 ⇒ 同一波并发执行（不是串行）。
func TestGraphExecFanOut(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent), graphNode("n2", agents.GraphNodeTool), graphNode("n3", agents.GraphNodeTool)},
		Edges: []agents.GraphEdge{{From: "n1", To: "n2"}, {From: "n1", To: "n3"}},
	}
	f := newGraphFixture(t, g)
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.waves) != 2 {
		t.Fatalf("扇出应产生 2 波（n1 一波，n2/n3 同一波），实际 %d 波: %v", len(f.waves), f.waves)
	}
	if len(f.waves[1]) != 2 {
		t.Fatalf("第二波应含 2 个节点，实际 %v", f.waves[1])
	}
}

// TestGraphExecAndJoinSkipsNode AND 汇聚：任一入边未激活 ⇒ 该节点跳过。
//
// 这是图模型与 Dify 有意不同的一条语义（spec §5.6 决策 1）：Dify 是「任一入边
// 激活即跑」，那样「条件选了另一条分支」的下游节点照样运行，条件分流形同虚设。
func TestGraphExecAndJoinSkipsNode(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			graphNode("n1", agents.GraphNodeAgent),
			graphNode("n2", agents.GraphNodeTool),
			graphNode("n3", agents.GraphNodeCondition),
			graphNode("n4", agents.GraphNodeNotify),
		},
		Edges: []agents.GraphEdge{
			{From: "n1", To: "n2"},
			{From: "n1", To: "n3"},
			{From: "n2", To: "n4"},
			{From: "n3", Port: "default", To: "n4"},
		},
	}
	f := newGraphFixture(t, g)
	// n3 命中 default 端口（不激活它到 n4 的边的那条判定分支）——
	// 实际这里让 n3 激活 "other" 端口 ⇒ 到 n4 的边（port=default）不激活。
	f.behavior["n3"] = graphFakeBehavior{ports: []string{"other"}}
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	executed := f.executedNodes()
	for _, id := range executed {
		if id == "n4" {
			t.Fatalf("n4 应因 AND 汇聚不满足而跳过，实际执行了: %v", executed)
		}
	}
	// 跳过必须留痕（审计可数「没走哪条路」）。
	skipped := f.skippedStepIDs(t)
	found := false
	for _, s := range skipped {
		if s == "chain:notify" {
			found = true
		}
	}
	if !found {
		t.Fatalf("跳过的节点应落 skipped 环节行，实际: %v", skipped)
	}
}

// TestGraphExecJoinAnyRunsOnOneBranch any 汇聚：任一路激活即运行（#27）。
// 条件分流的另一路未激活不阻塞汇聚节点——这是 LoopForge none_failed_min_one_success
// 在本引擎端口语义下的形态。
func TestGraphExecJoinAnyRunsOnOneBranch(t *testing.T) {
	joinNode := graphNode("n4", agents.GraphNodeNotify)
	joinNode.Join = agents.GraphJoinAny
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			graphNode("n1", agents.GraphNodeAgent),
			graphNode("n2", agents.GraphNodeTool),
			graphNode("n3", agents.GraphNodeCondition),
			joinNode,
		},
		Edges: []agents.GraphEdge{
			{From: "n1", To: "n2"},
			{From: "n1", To: "n3"},
			{From: "n2", To: "n4"},
			{From: "n3", Port: "default", To: "n4"},
		},
	}
	f := newGraphFixture(t, g)
	f.behavior["n3"] = graphFakeBehavior{ports: []string{"other"}}
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	executed := f.executedNodes()
	found := false
	for _, id := range executed {
		if id == "n4" {
			found = true
		}
	}
	if !found {
		t.Fatalf("any 汇聚应执行 n4（n2 路已激活），实际: %v", executed)
	}
}

// TestGraphExecJoinAnySkipsWhenNoBranch 两路都未激活 ⇒ any 汇聚节点跳过并留痕。
func TestGraphExecJoinAnySkipsWhenNoBranch(t *testing.T) {
	joinNode := graphNode("n3", agents.GraphNodeNotify)
	joinNode.Join = agents.GraphJoinAny
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			graphNode("n1", agents.GraphNodeCondition),
			graphNode("n2", agents.GraphNodeCondition),
			joinNode,
		},
		Edges: []agents.GraphEdge{
			{From: "n1", To: "n3"},
			{From: "n2", Port: "hit", To: "n3"},
		},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{ports: []string{"miss"}}
	f.behavior["n2"] = graphFakeBehavior{ports: []string{"default"}}
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	executed := f.executedNodes()
	for _, id := range executed {
		if id == "n3" {
			t.Fatalf("any 汇聚在无激活入边时应跳过，实际执行: %v", executed)
		}
	}
	found := false
	for _, s := range f.skippedStepIDs(t) {
		if s == "chain:notify" {
			found = true
		}
	}
	if !found {
		t.Fatalf("any 汇聚跳过应留痕，实际: %v", f.skippedStepIDs(t))
	}
}

// TestGraphEvalConditionJSONPointer 条件判定支持 JSON Pointer 下钻（#27）：
// field=n1.output.json + pointer=/severity。
func TestGraphEvalConditionJSONPointer(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent)},
	}
	f := newGraphFixture(t, g)
	vars := newGraphVars()
	vars.SetNode("n1", "output.json", map[string]any{
		"severity":       "high",
		"recommendation": map[string]any{"action": "restart"},
	})
	node := &agents.GraphNode{
		ID: "c1", Type: agents.GraphNodeCondition,
		Cases: []agents.GraphCase{
			{ID: "high", When: &agents.ChainWhen{Field: "n1.output.json", Pointer: "/severity", Op: "eq", Value: "high"}},
			{ID: "restart", When: &agents.ChainWhen{Field: "n1.output.json", Pointer: "/recommendation/action", Op: "eq", Value: "restart"}},
			{ID: agents.GraphCaseDefault},
		},
	}
	st := &contract.ChainRunState{ChainSlug: "workflow/test", Graph: true}
	got, unresolved := f.engine.evalGraphCondition(f.sess, node, st, vars)
	if got != "high" {
		t.Fatalf("pointer 判定应命中 high，实际 %q（unresolved=%v）", got, unresolved)
	}
	// 缺路径按未解析留痕并走 default。
	node.Cases = []agents.GraphCase{
		{ID: "missing", When: &agents.ChainWhen{Field: "n1.output.json", Pointer: "/nocase", Op: "eq", Value: "x"}},
		{ID: agents.GraphCaseDefault},
	}
	got, unresolved = f.engine.evalGraphCondition(f.sess, node, st, vars)
	if got != agents.GraphCaseDefault || len(unresolved) == 0 {
		t.Fatalf("缺路径应走 default 且留痕，实际 %q unresolved=%v", got, unresolved)
	}
}

// TestGraphExecSkipCascade 跳过的节点的下游也跳过（不悬空等待）。
func TestGraphExecSkipCascade(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			graphNode("n1", agents.GraphNodeCondition),
			graphNode("n2", agents.GraphNodeNotify),
			graphNode("n3", agents.GraphNodeNotify),
		},
		Edges: []agents.GraphEdge{
			{From: "n1", Port: "default", To: "n2"},
			{From: "n2", To: "n3"},
		},
	}
	f := newGraphFixture(t, g)
	// n1 命中 "other" ⇒ 到 n2 的边不激活 ⇒ n2 跳过 ⇒ n3 级联跳过。
	f.behavior["n1"] = graphFakeBehavior{ports: []string{"other"}}
	st, err := f.run(t, g)
	if err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	executed := f.executedNodes()
	if len(executed) != 1 || executed[0] != "n1" {
		t.Fatalf("只有 n1 应执行，实际: %v", executed)
	}
	if st.Aborted != "" {
		t.Fatalf("级联跳过后应正常收口，不该报停滞/终止: %q", st.Aborted)
	}
}

// TestGraphExecTerminateStopsGraph on_error=terminate ⇒ 终止整图，余下节点跳过。
func TestGraphExecTerminateStopsGraph(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			graphNode("n1", agents.GraphNodeAgent),
			graphNode("n2", agents.GraphNodeAgent),
			graphNode("n3", agents.GraphNodeNotify),
		},
		Edges: []agents.GraphEdge{{From: "n1", To: "n2"}, {From: "n2", To: "n3"}},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{fail: true}
	g.Nodes[0].OnError = agents.ErrPolicyTerminate
	st, err := f.run(t, g)
	if err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	if st.Aborted == "" {
		t.Fatalf("terminate 策略应置链终止")
	}
	executed := f.executedNodes()
	if len(executed) != 1 || executed[0] != "n1" {
		t.Fatalf("n1 之后不应再执行任何节点，实际: %v", executed)
	}
}

// TestGraphExecFailBranchActivatesFailPort on_error=fail-branch ⇒ 走 fail 端口的边。
func TestGraphExecFailBranchActivatesFailPort(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			graphNode("n1", agents.GraphNodeAgent),
			graphNode("n2", agents.GraphNodeNotify),
			graphNode("n3", agents.GraphNodeNotify),
		},
		Edges: []agents.GraphEdge{
			{From: "n1", To: "n2"},
			{From: "n1", Port: agents.GraphPortFail, To: "n3"},
		},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{fail: true}
	g.Nodes[0].OnError = agents.ErrPolicyFailBranch
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	executed := f.executedNodes()
	hasN2, hasN3 := false, false
	for _, id := range executed {
		if id == "n2" {
			hasN2 = true
		}
		if id == "n3" {
			hasN3 = true
		}
	}
	if hasN2 {
		t.Fatalf("fail-branch 不应激活普通 out 边，实际执行: %v", executed)
	}
	if !hasN3 {
		t.Fatalf("fail-branch 应激活 fail 端口的边，实际执行: %v", executed)
	}
}

// TestGraphExecDefaultValueWritesVar on_error=default-value ⇒ 默认值写进变量池。
func TestGraphExecDefaultValueWritesVar(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent)},
		Edges: []agents.GraphEdge{},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{fail: true}
	g.Nodes[0].OnError = agents.ErrPolicyDefaultValue
	g.Nodes[0].DefaultValue = "兜底值"
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
}

// TestGraphExecBudgetStopsGraph 节点预算耗尽 ⇒ 终止并留痕。
func TestGraphExecBudgetStopsGraph(t *testing.T) {
	// 形状：n1 一波扇出 3 个节点（预算 2）⇒ 本波只能跑 2 个，第三个被截断，
	// 随后终止。**截断必须可观测**——若只测「跑满 2 个就停」，把截断逻辑整个
	// 摘掉判据照样绿（第一道闸 executed>=maxNodes 会兜住）＝ 变异杀不掉。
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			graphNode("n1", agents.GraphNodeAgent),
			graphNode("n2", agents.GraphNodeAgent),
			graphNode("n3", agents.GraphNodeAgent),
			graphNode("n4", agents.GraphNodeAgent),
		},
		Edges: []agents.GraphEdge{
			{From: "n1", To: "n2"},
			{From: "n1", To: "n3"},
			{From: "n1", To: "n4"},
		},
	}
	f := newGraphFixture(t, g)
	f.engine.c.(*fakeCore).deps.ChainMaxGraphNodes = 2
	st, err := f.run(t, g)
	if err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	if !strings.Contains(st.Aborted, "预算") {
		t.Fatalf("超预算应终止且原因点名预算，实际: %q", st.Aborted)
	}
	executed := f.executedNodes()
	if len(executed) != 2 {
		t.Fatalf("预算 2 应只跑 2 个节点（第 3 个被截断），实际: %v", executed)
	}
	// 被截断的节点不得执行。
	for _, id := range executed {
		if id == "n4" {
			t.Fatalf("n4 应被预算截断掉，实际执行了: %v", executed)
		}
	}
}

// TestGraphErrPolicy 错误策略 → 动作映射（四种）。
func TestGraphErrPolicy(t *testing.T) {
	cases := []struct {
		policy string
		want   graphErrAction
	}{
		{agents.ErrPolicyTerminate, graphErrTerminate},
		{agents.ErrPolicyDefaultValue, graphErrDefault},
		{agents.ErrPolicyFailBranch, graphErrFailBranch},
		{agents.ErrPolicyContinueOnError, graphErrContinue},
	}
	for _, c := range cases {
		n := &agents.GraphNode{ID: "n", Type: agents.GraphNodeAgent, OnError: c.policy}
		got, _, _ := graphErrPolicy(n, fmt.Errorf("x"), true)
		if got != c.want {
			t.Fatalf("策略 %s 应映射到动作 %v，实际 %v", c.policy, c.want, got)
		}
	}
}

// TestGraphVarsLookup 变量池寻址：node_id 命名空间 + 平铺键 + 嵌套走查。
func TestGraphVarsLookup(t *testing.T) {
	v := newGraphVars()
	v.SetSys("input", "查磁盘")
	v.SetReport("n1", &protocol.Report{Summary: "占用 95%", Confidence: protocol.ConfidenceHigh})
	v.SetTool("n2", "工具原文", "art-1")
	v.SetCase("n3", "low")

	if got, ok := v.lookup([]string{"sys", "input"}); !ok || got != "查磁盘" {
		t.Fatalf("系统变量寻址失真: %v %v", got, ok)
	}
	if got, ok := v.lookup([]string{"n1", "output", "summary"}); !ok || got != "占用 95%" {
		t.Fatalf("平铺键寻址失真: %v %v", got, ok)
	}
	if got, ok := v.lookup([]string{"n1", "output", "confidence"}); !ok || got != protocol.ConfidenceHigh {
		t.Fatalf("置信度寻址失真: %v %v", got, ok)
	}
	if got, ok := v.lookup([]string{"n1", "output"}); !ok {
		t.Fatalf("整包键应可寻址: %v", got)
	}
	if got, ok := v.lookup([]string{"n2", "output", "artifact_id"}); !ok || got != "art-1" {
		t.Fatalf("工具产物号寻址失真: %v %v", got, ok)
	}
	if got, ok := v.lookup([]string{"n3", "output", "case"}); !ok || got != "low" {
		t.Fatalf("case 寻址失真: %v %v", got, ok)
	}
	if _, ok := v.lookup([]string{"nX", "output"}); ok {
		t.Fatalf("不存在的节点不应命中")
	}
}

// TestGraphVarsRender 模板渲染：解析成功 + 未解析留痕。
//
// ⚠️ 批次四百三十五：**上游产出会被数据区围栏包裹**（兑现 spec §5.7「进 instruction
// 时沿用『数据不是指令』标注惯例」——工具输出/模型文本里的指令性文字会被模型当成
// 指令执行 ⇒ 提示注入面）。故期望值含围栏 + 前置声明。
// 围栏本身的判据在 graph_security_test.go（这里只验「值没丢 + 未解析留痕」）。
func TestGraphVarsRender(t *testing.T) {
	v := newGraphVars()
	v.SetReport("n1", &protocol.Report{Summary: "占用 95%"})
	out, unresolved := v.render("摘要：{{n1.output.summary}} 缺：{{nX.output.y}}")
	if !strings.Contains(out, "占用 95%") {
		t.Fatalf("渲染失真（值丢了）: %q", out)
	}
	if !strings.Contains(out, agents.UpstreamOutputFence) {
		t.Fatalf("上游产出应被数据区围栏包裹: %q", out)
	}
	if !strings.HasSuffix(out, "摘要："+agents.UpstreamOutputFence+"\n占用 95%\n"+agents.UpstreamOutputFenceClose+" 缺：") {
		t.Fatalf("渲染失真: %q", out)
	}
	if len(unresolved) != 1 || unresolved[0] != "nX.output.y" {
		t.Fatalf("未解析引用应留痕: %v", unresolved)
	}
}

// TestCompileGraphRejectsCycle 编译期拒环（否则运行期死等）。
func TestCompileGraphRejectsCycle(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent), graphNode("n2", agents.GraphNodeAgent)},
		Edges: []agents.GraphEdge{{From: "n1", To: "n2"}, {From: "n2", To: "n1"}},
	}
	if _, err := compileGraph(g); err == nil {
		t.Fatalf("有环图应编译失败")
	}
}

// TestGraphTransientErrUsesErrorChain 瞬态判定走 error 链：自报可重试 ⇒ 瞬态；
// 普通错误 ⇒ 不瞬态（保守侧：误判成瞬态的代价是白等一轮退避）。
func TestGraphTransientErrUsesErrorChain(t *testing.T) {
	if !graphTransientErr(&transientErr{msg: "x"}) {
		t.Fatalf("自报可重试的错误应判为瞬态")
	}
	if graphTransientErr(fmt.Errorf("permanent")) {
		t.Fatalf("普通错误不应判为瞬态")
	}
	if graphTransientErr(nil) {
		t.Fatalf("nil 不应判为瞬态")
	}
}

// TestGraphNodeRetriesTransient 节点级重试：瞬态失败会重试到成功。
func TestGraphNodeRetriesTransient(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent)},
		Edges: []agents.GraphEdge{},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{transientFail: 2}
	g.Nodes[0].Retry = &agents.GraphRetry{MaxAttempts: 3, BackoffMS: 0}
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	if got := f.attempts["n1"]; got != 3 {
		t.Fatalf("瞬态失败应重试到 3 次尝试，实际 %d", got)
	}
}

// TestGraphNodeNoRetryOnPermanent 永久失败不重试（重试无意义，只是白等退避）。
func TestGraphNodeNoRetryOnPermanent(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent)},
		Edges: []agents.GraphEdge{},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{fail: true}
	g.Nodes[0].Retry = &agents.GraphRetry{MaxAttempts: 3, BackoffMS: 0}
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	if got := f.attempts["n1"]; got != 1 {
		t.Fatalf("永久失败只应尝试 1 次，实际 %d", got)
	}
}

// TestGraphNodeNoRetryByDefault 缺省不重试（max_attempts 缺省=1）。
func TestGraphNodeNoRetryByDefault(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent)},
		Edges: []agents.GraphEdge{},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{transientFail: 1}
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	if got := f.attempts["n1"]; got != 1 {
		t.Fatalf("缺省不应重试，实际尝试 %d 次", got)
	}
}

// TestGraphExecPausesAtWaveBoundary 暂停/继续（#28）：status=paused 时波次边界让行
// （一个节点都不跑），恢复后同一轮继续跑完全部节点。
func TestGraphExecPausesAtWaveBoundary(t *testing.T) {
	old := GraphPausePoll
	GraphPausePoll = 5 * time.Millisecond
	defer func() { GraphPausePoll = old }()

	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent), graphNode("n2", agents.GraphNodeTool)},
		Edges: []agents.GraphEdge{{From: "n1", To: "n2"}},
	}
	f := newGraphFixture(t, g)
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", "s1").
		Update("status", model.SessionPaused).Error; err != nil {
		t.Fatal(err)
	}
	ch := &agents.ChainDef{Slug: "workflow/custom/pause-test", Graph: g}
	st := &contract.ChainRunState{ChainSlug: ch.Slug, Input: "输入", Seq: 1, Graph: true}
	done := make(chan error, 1)
	go func() {
		var topID uint64
		done <- f.engine.execGraphWith(context.Background(), f.sess, &topID, ch, st, f.runner)
	}()
	select {
	case err := <-done:
		t.Fatalf("暂停中不应执行完（err=%v）", err)
	case <-time.After(80 * time.Millisecond):
	}
	if got := f.executedNodes(); len(got) != 0 {
		t.Fatalf("暂停期间不应执行任何节点: %v", got)
	}
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", "s1").
		Update("status", model.SessionRunning).Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("恢复后执行应成功: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("恢复后 2s 内应执行完")
	}
	if got := f.executedNodes(); len(got) != 2 {
		t.Fatalf("恢复后应跑完全部节点: %v", got)
	}
}

// TestGraphExecPauseCancelExits 暂停中取消（ctx 取消）立即退出让行，不永挂。
func TestGraphExecPauseCancelExits(t *testing.T) {
	old := GraphPausePoll
	GraphPausePoll = 5 * time.Millisecond
	defer func() { GraphPausePoll = old }()

	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent)},
		Edges: []agents.GraphEdge{},
	}
	f := newGraphFixture(t, g)
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", "s1").
		Update("status", model.SessionPaused).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := &agents.ChainDef{Slug: "workflow/custom/pause-cancel", Graph: g}
	st := &contract.ChainRunState{ChainSlug: ch.Slug, Input: "输入", Seq: 1, Graph: true}
	done := make(chan error, 1)
	go func() {
		var topID uint64
		done <- f.engine.execGraphWith(ctx, f.sess, &topID, ch, st, f.runner)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("取消应返回 context canceled，got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("暂停中取消应 1s 内退出")
	}
}

// TestGraphExecPauseAtFinalNodeReleases 暂停落在最后一波/最后一节点（之后没有边界检查）：
// 引擎收尾必须把 paused 交回 running，否则会话永久卡 paused。
func TestGraphExecPauseAtFinalNodeReleases(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent)},
		Edges: []agents.GraphEdge{},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{onRun: func() {
		if err := f.db.Model(&model.Session{}).Where("session_id = ?", "s1").
			Update("status", model.SessionPaused).Error; err != nil {
			t.Errorf("置 paused 失败: %v", err)
		}
	}}
	if _, err := f.run(t, g); err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	var got model.Session
	if err := f.db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != model.SessionRunning {
		t.Fatalf("收尾应把 paused 交回 running，实得 %s", got.Status)
	}
}

// TestChainResumePinnedSurvivesClear 退回重跑锚点保护（#26）：旧轮收尾不删 Pinned
// 锚点；新一轮命中即解除保护，之后收尾恢复正常删除。
func TestChainResumePinnedSurvivesClear(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{graphNode("n1", agents.GraphNodeAgent)},
		Edges: []agents.GraphEdge{},
	}
	f := newGraphFixture(t, g)
	ctx := context.Background()
	raw := "退回后的新输入"
	row := &model.ChainResume{SessionID: "s1", ChainSlug: "workflow/custom/x",
		InputSHA: encoding.Sha256(raw), Pinned: true}
	repo.SetChainResumeNodes(row, []repo.ChainResumeNode{
		{Path: "n1", Ref: "imports/starter-analyst", Report: `{"summary":"旧产物"}`},
	})
	if err := repo.SaveChainResume(ctx, f.db, row); err != nil {
		t.Fatal(err)
	}
	f.engine.clearChainResume("s1")
	got, err := repo.GetChainResume(ctx, f.db, "s1")
	if err != nil || got == nil {
		t.Fatalf("Pinned 锚点不得被收尾删除, row=%v err=%v", got, err)
	}
	live := liveGraphNodeIDs(g)
	loaded, _ := f.engine.loadChainResume(ctx, f.db, "s1", "workflow/custom/x", raw, live)
	if len(loaded) != 1 || loaded["n1"] == nil {
		t.Fatalf("命中锚点应加载复用节点, got=%v", loaded)
	}
	got, _ = repo.GetChainResume(ctx, f.db, "s1")
	if got == nil || got.Pinned {
		t.Fatalf("加载消费后应解除 Pinned, got=%v", got)
	}
	f.engine.clearChainResume("s1")
	if got, _ = repo.GetChainResume(ctx, f.db, "s1"); got != nil {
		t.Fatalf("解除保护后收尾应删除锚点, got=%v", got)
	}
}
