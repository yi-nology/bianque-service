package wfengine_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yi-nology/goagent-runtime/runtime"
	"github.com/yi-nology/goagent-runtime/workflow"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/wfengine"
)

// node 构造一个 v3 图节点（缺省 type=agent 由模型侧归一）。
func node(id, typ string, opts ...func(*agents.GraphNode)) agents.GraphNode {
	n := agents.GraphNode{ID: id, Type: typ}
	for _, o := range opts {
		o(&n)
	}
	return n
}

// edge 构造一条出边（port 空=out）。
func edge(from, to, port string, opts ...func(*agents.GraphEdge)) agents.GraphEdge {
	e := agents.GraphEdge{From: from, To: to, Port: port}
	for _, o := range opts {
		o(&e)
	}
	return e
}

// withInstr / withAgentRef 常用节点配置。
func withInstr(s string) func(*agents.GraphNode) {
	return func(n *agents.GraphNode) { n.Instruction = s }
}
func withSlug(s string) func(*agents.GraphNode) { return func(n *agents.GraphNode) { n.Agent = s } }
func withWhen(w agents.ChainWhen) func(*agents.GraphEdge) {
	return func(e *agents.GraphEdge) { e.When = &w }
}

// def 构造 v3 图工作流。
func def(slug string, nodes []agents.GraphNode, edges []agents.GraphEdge) agents.ChainDef {
	return agents.ChainDef{Slug: slug, Graph: &agents.GraphDef{
		Slug: slug, Version: agents.GraphVersion, Nodes: nodes, Edges: edges,
	}}
}

// TestReadOnly 只读子集分类器：迁移名单的判据面（fail-closed）。
func TestReadOnly(t *testing.T) {
	agentStep := func(id string) agents.GraphNode {
		return node(id, agents.GraphNodeAgent, withSlug("disk"), withInstr("分析"))
	}
	condNode := func(id string, cases ...agents.GraphCase) agents.GraphNode {
		return node(id, agents.GraphNodeCondition, func(n *agents.GraphNode) { n.Cases = cases })
	}
	defaultCase := agents.GraphCase{ID: agents.GraphCaseDefault}
	c1 := agents.GraphCase{ID: "c1", When: &agents.ChainWhen{Field: "report", Op: "contains", Value: "磁盘"}}

	cases := []struct {
		name  string
		def   agents.ChainDef
		want  bool
		whyIn string
	}{
		{"v2 树模型拒绝", agents.ChainDef{Slug: "w/old", Steps: []agents.ChainStep{{Type: "agent"}}}, false, "v2"},
		{"agent→tool 图", def("w/ok", []agents.GraphNode{
			agentStep("a1"),
			node("t1", agents.GraphNodeTool, func(n *agents.GraphNode) { n.Tool = "disk_usage" }),
		}, []agents.GraphEdge{edge("a1", "t1", "")}), true, ""},
		{"condition 带兜底", def("w/cond", []agents.GraphNode{
			agentStep("a1"), condNode("c", c1, defaultCase), agentStep("a2"),
		}, []agents.GraphEdge{edge("a1", "c", ""), edge("c", "a2", "c1"), edge("c", "a2", "default")}), true, ""},
		{"join=any 条件汇合", def("w/join-any", []agents.GraphNode{
			agentStep("t"), agentStep("e"), node("m", agents.GraphNodeAgent, withSlug("f"), withInstr("x"), func(n *agents.GraphNode) { n.Join = "any" }),
		}, []agents.GraphEdge{edge("t", "m", ""), edge("e", "m", "")}), true, ""},
		{"approval 拒绝", def("w/ap", []agents.GraphNode{
			node("ap", agents.GraphNodeApproval, func(n *agents.GraphNode) { n.Prompt = "批准？" }),
		}, nil), false, "approval"},
		{"chain 子链拒绝", def("w/chain", []agents.GraphNode{
			node("ch", agents.GraphNodeChain, func(n *agents.GraphNode) { n.Chain = "workflow/x" }),
		}, nil), false, "chain"},
		{"技能钉扎拒绝", def("w/skill", []agents.GraphNode{
			node("a1", agents.GraphNodeAgent, withSlug("disk"), withInstr("x"), func(n *agents.GraphNode) {
				n.Skill = &agents.SkillRef{Name: "s"}
			}),
		}, nil), false, "技能钉扎"},
		{"on_error=default-value 拒绝", def("w/oe", []agents.GraphNode{
			node("a1", agents.GraphNodeAgent, withSlug("disk"), withInstr("x"), func(n *agents.GraphNode) {
				n.OnError = agents.ErrPolicyDefaultValue
			}),
		}, nil), false, "default-value"},
		{"节点重试拒绝", def("w/retry", []agents.GraphNode{
			node("a1", agents.GraphNodeAgent, withSlug("disk"), withInstr("x"), func(n *agents.GraphNode) {
				n.Retry = &agents.GraphRetry{MaxAttempts: 2}
			}),
		}, nil), false, "重试"},
		{"节点超时拒绝", def("w/to", []agents.GraphNode{
			node("a1", agents.GraphNodeAgent, withSlug("disk"), withInstr("x"), func(n *agents.GraphNode) { n.TimeoutSec = 5 }),
		}, nil), false, "超时"},
		{"产物声明拒绝", def("w/art", []agents.GraphNode{
			node("a1", agents.GraphNodeAgent, withSlug("disk"), withInstr("x"), func(n *agents.GraphNode) { n.Produces = []string{"p"} }),
		}, nil), false, "产物声明"},
		{"condition 缺兜底拒绝", def("w/nofb", []agents.GraphNode{
			agentStep("a1"), condNode("c", c1),
		}, []agents.GraphEdge{edge("a1", "c", "")}), false, "兜底"},
		{"condition 出边缺 port 拒绝", def("w/noport", []agents.GraphNode{
			agentStep("a1"), condNode("c", c1, defaultCase), agentStep("a2"),
		}, []agents.GraphEdge{edge("a1", "c", ""), edge("c", "a2", "")}), false, "必须带 port"},
		{"fail 端口拒绝", def("w/failport", []agents.GraphNode{
			agentStep("a1"), agentStep("a2"),
		}, []agents.GraphEdge{edge("a1", "a2", agents.GraphPortFail)}), false, "port"},
		{"兜底边拒绝", def("w/defedge", []agents.GraphNode{
			agentStep("a1"), agentStep("a2"),
		}, []agents.GraphEdge{edge("a1", "a2", "", func(e *agents.GraphEdge) { e.Default = true })}), false, "兜底边"},
		{"join 词表外拒绝", def("w/join", []agents.GraphNode{
			agentStep("a1"), agentStep("a2"), node("m", agents.GraphNodeAgent, withSlug("f"), withInstr("x"), func(n *agents.GraphNode) { n.Join = "weird" }),
		}, []agents.GraphEdge{edge("a1", "m", ""), edge("a2", "m", "")}), false, "join"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, why := wfengine.ReadOnly(tc.def)
			if ok != tc.want {
				t.Fatalf("ReadOnly=%v want %v（why=%s）", ok, tc.want, why)
			}
			if !tc.want && tc.whyIn != "" && !strings.Contains(why, tc.whyIn) {
				t.Fatalf("拒绝原因 %q 应包含 %q", why, tc.whyIn)
			}
			if tc.want && why != "" {
				t.Fatalf("可迁移工作流不应带拒绝原因：%s", why)
			}
		})
	}
}

// 假执行体：按调用顺序记录。
type fakeDeps struct {
	mu    sync.Mutex
	calls []string
	agent func(slug, instruction string) (string, error)
	tool  func(tool string, args map[string]any) (map[string]any, error)
	cond  func(when agents.ChainWhen, in workflow.Input) (bool, error)
}

func (f *fakeDeps) deps() wfengine.Deps {
	return wfengine.Deps{
		Agent: func(_ context.Context, _, slug, instruction string) (string, error) {
			f.mu.Lock()
			f.calls = append(f.calls, "agent:"+slug)
			f.mu.Unlock()
			if f.agent != nil {
				return f.agent(slug, instruction)
			}
			return "A:" + slug + ":" + instruction, nil
		},
		Tool: func(_ context.Context, _, tool string, args map[string]any) (map[string]any, error) {
			f.mu.Lock()
			f.calls = append(f.calls, "tool:"+tool)
			f.mu.Unlock()
			if f.tool != nil {
				return f.tool(tool, args)
			}
			return map[string]any{"ok": true}, nil
		},
		Cond: func(_ context.Context, when agents.ChainWhen, in workflow.Input) (bool, error) {
			f.mu.Lock()
			f.calls = append(f.calls, "cond:"+when.Field)
			f.mu.Unlock()
			if f.cond != nil {
				return f.cond(when, in)
			}
			return strings.Contains(when.Value.(string), "yes"), nil
		},
	}
}

func (f *fakeDeps) seq() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	copy(out, f.calls)
	return out
}

// facBinder 把 *runtime.Workflow 适配成 wfengine.Binder（Bind 返回
// *runtime.WorkflowApp，接口签名需要 App 形态——Go 接口不变协变）。
type facBinder struct{ f *runtime.Workflow }

func (b facBinder) Bind(g *workflow.Graph) (wfengine.App, error) { return b.f.Bind(g) }

func newRunner(t *testing.T, fd *fakeDeps) *wfengine.Runner {
	t.Helper()
	fac, err := runtime.NewWorkflow(runtime.WorkflowConfig{})
	if err != nil {
		t.Fatalf("装配 facade 失败: %v", err)
	}
	t.Cleanup(func() { _ = fac.Close() })
	r, err := wfengine.NewRunner(facBinder{fac}, fd.deps())
	if err != nil {
		t.Fatalf("装配 Runner 失败: %v", err)
	}
	return r
}

func stepStatus(res *workflow.Result, id string) string {
	for _, s := range res.Steps {
		if s.ID == id {
			return s.Status
		}
	}
	return ""
}

// TestRunSequential agent → tool → agent：顺序、模板渲染（{{input}} 与
// {{<nodeID>.output}}）、输出投影。
func TestRunSequential(t *testing.T) {
	fd := &fakeDeps{}
	fd.tool = func(tool string, args map[string]any) (map[string]any, error) {
		if tool != "disk_usage" {
			t.Fatalf("工具名错: %s", tool)
		}
		// 参数模板已被渲染（{{input}} → 链根输入原文）。
		if got, _ := args["host"].(string); got != "node-1 磁盘告警" {
			t.Fatalf("参数模板未渲染: %v", args)
		}
		return map[string]any{"usage": 88.5, "status": "warn"}, nil
	}
	r := newRunner(t, fd)
	d := def("workflow/check", []agents.GraphNode{
		node("a1", agents.GraphNodeAgent, withSlug("disk"), withInstr("分析 {{input}}")),
		node("t1", agents.GraphNodeTool, func(n *agents.GraphNode) {
			n.Tool = "disk_usage"
			n.Args = map[string]any{"host": "{{input}}"}
		}),
		node("a2", agents.GraphNodeAgent, withSlug("report"), withInstr("汇总 {{t1.output}} 无{{ghost.output}}占位")),
	}, []agents.GraphEdge{edge("a1", "t1", ""), edge("t1", "a2", "")})
	res, err := r.Run(context.Background(), "run-seq", d, "node-1 磁盘告警")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if res.Status != "succeeded" {
		t.Fatalf("终态应 succeeded：%s", res.Status)
	}
	want := []string{"agent:disk", "tool:disk_usage", "agent:report"}
	if got := fd.seq(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("调用顺序错: %v want %v", got, want)
	}
	// {{input}} 渲染。
	if v, ok := res.Outputs["a1"]["final"]; !ok {
		t.Fatal("a1 缺 final 输出")
	} else if s, _ := v.AsString(); !strings.Contains(s, "node-1 磁盘告警") {
		t.Fatalf("{{input}} 未渲染: %s", s)
	}
	// {{t1.output}} 渲染为工具结果 JSON；未解析变量渲染为空串。
	if v, ok := res.Outputs["a2"]["final"]; !ok {
		t.Fatal("a2 缺 final 输出")
	} else if s, _ := v.AsString(); !strings.Contains(s, `"usage"`) || !strings.Contains(s, "无占位") {
		t.Fatalf("变量渲染不符: %s", s)
	}
	// 工具输出字段保真。
	if v, ok := res.Outputs["t1"]["usage"]; !ok {
		t.Fatal("t1 缺 usage 输出")
	} else if f, err := v.AsNumber(); err != nil || f != 88.5 {
		t.Fatalf("业务字段应保真: %v %v", f, err)
	}
}

// TestEdgeWhenGating 边级 When：false 的边不激活 ⇒ 目标跳过；另一路照常。
func TestEdgeWhenGating(t *testing.T) {
	yes := agents.ChainWhen{Field: "flag", Op: "eq", Value: "yes"}
	no := agents.ChainWhen{Field: "flag", Op: "eq", Value: "no"}
	fd := &fakeDeps{}
	fd.cond = func(when agents.ChainWhen, _ workflow.Input) (bool, error) {
		return when.Value == "yes", nil
	}
	r := newRunner(t, fd)
	d := def("workflow/gate", []agents.GraphNode{
		node("a1", agents.GraphNodeAgent, withSlug("disk"), withInstr("初检")),
		node("g1", agents.GraphNodeAgent, withSlug("on"), withInstr("命中路")),
		node("g2", agents.GraphNodeAgent, withSlug("off"), withInstr("未命中路")),
	}, []agents.GraphEdge{
		edge("a1", "g1", "", withWhen(yes)),
		edge("a1", "g2", "", withWhen(no)),
	})
	res, err := r.Run(context.Background(), "run-gate", d, "x")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if got := stepStatus(res, "g1"); got != "succeeded" {
		t.Fatalf("命中边目标应执行：%s", got)
	}
	if got := stepStatus(res, "g2"); got != "skipped" {
		t.Fatalf("未命中边目标应 skipped：%s", got)
	}
}

// TestConditionBranchesAndMerge condition 端口 + 分支经 join=any 汇合。
func TestConditionBranchesAndMerge(t *testing.T) {
	c1 := agents.GraphCase{ID: "c1", When: &agents.ChainWhen{Field: "report", Op: "contains", Value: "磁盘"}}
	defaultCase := agents.GraphCase{ID: agents.GraphCaseDefault}
	d := def("workflow/cond", []agents.GraphNode{
		node("a1", agents.GraphNodeAgent, withSlug("disk"), withInstr("初检")),
		node("c", agents.GraphNodeCondition, func(n *agents.GraphNode) { n.Cases = []agents.GraphCase{c1, defaultCase} }),
		node("then", agents.GraphNodeAgent, withSlug("disk-deep"), withInstr("深挖")),
		node("els", agents.GraphNodeAgent, withSlug("net"), withInstr("转网络")),
		node("m", agents.GraphNodeAgent, withSlug("final"), withInstr("汇合"), func(n *agents.GraphNode) { n.Join = "any" }),
	}, []agents.GraphEdge{
		edge("a1", "c", ""),
		edge("c", "then", "c1"),
		edge("c", "els", agents.GraphCaseDefault),
		edge("then", "m", ""),
		edge("els", "m", ""),
	})

	run := func(t *testing.T, input, wantPort string, wantRan, wantSkip string) {
		t.Helper()
		fd := &fakeDeps{}
		fd.cond = func(when agents.ChainWhen, in workflow.Input) (bool, error) {
			iv, _ := in.Run["input"].AsString()
			return strings.Contains(iv, "磁盘"), nil
		}
		r := newRunner(t, fd)
		res, err := r.Run(context.Background(), "run-cond-"+wantPort, d, input)
		if err != nil {
			t.Fatalf("Run 失败: %v", err)
		}
		if v, ok := res.Outputs["c"]["port"]; !ok {
			t.Fatal("c 缺 port 输出")
		} else if s, _ := v.AsString(); s != wantPort {
			t.Fatalf("port=%s want %s", s, wantPort)
		}
		if got := stepStatus(res, wantRan); got != "succeeded" {
			t.Fatalf("%s 应执行：%s", wantRan, got)
		}
		if got := stepStatus(res, wantSkip); got != "skipped" {
			t.Fatalf("%s 应 skipped：%s", wantSkip, got)
		}
		if got := stepStatus(res, "m"); got != "succeeded" {
			t.Fatalf("汇合节点应执行：%s", got)
		}
	}
	t.Run("命中 c1", func(t *testing.T) { run(t, "磁盘告警", "c1", "then", "els") })
	t.Run("走 default", func(t *testing.T) { run(t, "网络抖动", "default", "els", "then") })
}

// TestParallelFanOutJoinAll 扇出并行（屏障证明同波次）+ join=all 汇聚。
func TestParallelFanOutJoinAll(t *testing.T) {
	var arrived atomic.Int64
	both := make(chan struct{})
	fd := &fakeDeps{}
	fd.agent = func(slug, _ string) (string, error) {
		if slug == "p0" || slug == "p1" {
			if arrived.Add(1) == 2 {
				close(both)
			}
			select {
			case <-both:
			case <-time.After(3 * time.Second):
				return "", context.DeadlineExceeded
			}
		}
		return "ok:" + slug, nil
	}
	r := newRunner(t, fd)
	d := def("workflow/fan", []agents.GraphNode{
		node("pre", agents.GraphNodeAgent, withSlug("pre"), withInstr("预检")),
		node("p0", agents.GraphNodeAgent, withSlug("p0"), withInstr("a")),
		node("p1", agents.GraphNodeAgent, withSlug("p1"), withInstr("b")),
		node("join", agents.GraphNodeAgent, withSlug("join"), withInstr("汇总")),
	}, []agents.GraphEdge{
		edge("pre", "p0", ""), edge("pre", "p1", ""),
		edge("p0", "join", ""), edge("p1", "join", ""),
	})
	res, err := r.Run(context.Background(), "run-fan", d, "x")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if res.Status != "succeeded" {
		t.Fatalf("终态应 succeeded：%s", res.Status)
	}
	seen := map[string]bool{}
	for _, c := range fd.seq() {
		seen[c] = true
	}
	for _, want := range []string{"agent:p0", "agent:p1", "agent:join"} {
		if !seen[want] {
			t.Fatalf("缺少调用 %s（%v）", want, fd.seq())
		}
	}
}

// TestContinueOnErrorAbsorb agent/tool 缺省 continue-on-error：失败被吸收为
// 降级空产出，下游照常继续（不能变成 skip 阻断下游）。
func TestContinueOnErrorAbsorb(t *testing.T) {
	fd := &fakeDeps{}
	fd.agent = func(slug, _ string) (string, error) {
		if slug == "bad" {
			return "", context.DeadlineExceeded
		}
		return "ok", nil
	}
	r := newRunner(t, fd)
	d := def("workflow/degrade", []agents.GraphNode{
		node("bad", agents.GraphNodeAgent, withSlug("bad"), withInstr("失败步")),
		node("next", agents.GraphNodeAgent, withSlug("next"), withInstr("下游")),
	}, []agents.GraphEdge{edge("bad", "next", "")})
	res, err := r.Run(context.Background(), "run-degrade", d, "x")
	if err != nil {
		t.Fatalf("缺省降级不应中止运行: %v", err)
	}
	if got := stepStatus(res, "bad"); got != "succeeded" {
		t.Fatalf("降级步应记 succeeded（空产出）：%s", got)
	}
	if got := stepStatus(res, "next"); got != "succeeded" {
		t.Fatalf("下游应照常执行：%s", got)
	}
	if v, ok := res.Outputs["bad"]["final"]; !ok {
		t.Fatal("降级步缺 final 输出")
	} else if s, _ := v.AsString(); s != "" {
		t.Fatalf("降级产出应为空串：%q", s)
	}
}

// TestTerminateOnError agent 显式 terminate：失败中止运行。
func TestTerminateOnError(t *testing.T) {
	fd := &fakeDeps{}
	fd.agent = func(slug, _ string) (string, error) {
		if slug == "bad" {
			return "", context.DeadlineExceeded
		}
		return "ok", nil
	}
	r := newRunner(t, fd)
	d := def("workflow/term", []agents.GraphNode{
		node("bad", agents.GraphNodeAgent, withSlug("bad"), withInstr("失败步"), func(n *agents.GraphNode) {
			n.OnError = agents.ErrPolicyTerminate
		}),
		node("next", agents.GraphNodeAgent, withSlug("next"), withInstr("下游")),
	}, []agents.GraphEdge{edge("bad", "next", "")})
	res, err := r.Run(context.Background(), "run-term", d, "x")
	if err == nil {
		t.Fatal("terminate 策略失败应中止运行并返回错误")
	}
	if res != nil && stepStatus(res, "next") == "succeeded" {
		t.Fatal("中止后下游不得执行")
	}
}

// TestCompileRejects 编译期复核：非只读工作流一律拒绝（含 v2 树）。
func TestCompileRejects(t *testing.T) {
	fd := &fakeDeps{}
	deps := fd.deps()
	if _, err := wfengine.Compile(def("w/ap", []agents.GraphNode{
		node("ap", agents.GraphNodeApproval, func(n *agents.GraphNode) { n.Prompt = "批" }),
	}, nil), deps); err == nil || !strings.Contains(err.Error(), "只读子集") {
		t.Fatalf("approval 图应被拒绝：%v", err)
	}
	if _, err := wfengine.Compile(agents.ChainDef{Slug: "w/v2", Steps: []agents.ChainStep{{Type: "agent"}}}, deps); err == nil || !strings.Contains(err.Error(), "只读子集") {
		t.Fatalf("v2 树应被拒绝：%v", err)
	}
}

// TestRunnerValidates 装配期校验。
func TestRunnerValidates(t *testing.T) {
	if _, err := wfengine.NewRunner(nil, wfengine.Deps{}); err == nil {
		t.Fatal("nil Binder 应被拒绝")
	}
	fac, err := runtime.NewWorkflow(runtime.WorkflowConfig{})
	if err != nil {
		t.Fatalf("装配 facade 失败: %v", err)
	}
	defer func() { _ = fac.Close() }()
	if _, err := wfengine.NewRunner(facBinder{fac}, wfengine.Deps{}); err == nil {
		t.Fatal("零执行体应被拒绝")
	}
	fd := &fakeDeps{}
	r, err := wfengine.NewRunner(facBinder{fac}, fd.deps())
	if err != nil {
		t.Fatalf("装配 Runner 失败: %v", err)
	}
	if _, err := r.Run(context.Background(), "", def("w/x", []agents.GraphNode{
		node("a1", agents.GraphNodeAgent, withSlug("x"), withInstr("x")),
	}, nil), "x"); err == nil {
		t.Fatal("空 runID 应被拒绝")
	}
}

// TestRenderHook 渲染钩子优先：宿主注入 Render 时指令原样交给它（生产=
// 调度层变量池的围栏渲染；内置简易渲染仅作回退）。
func TestRenderHook(t *testing.T) {
	fd := &fakeDeps{}
	var gotPrompt string
	fd.agent = func(_, instruction string) (string, error) {
		gotPrompt = instruction
		return "ok", nil
	}
	d := fd.deps()
	// 钩子收到的是**原始模板**（未渲染），由宿主全权渲染。
	d.Render = func(nodeID, tpl string, _ workflow.Input) string {
		return "R[" + nodeID + "]" + tpl
	}
	fac, err := runtime.NewWorkflow(runtime.WorkflowConfig{})
	if err != nil {
		t.Fatalf("装配 facade 失败: %v", err)
	}
	defer func() { _ = fac.Close() }()
	r, err := wfengine.NewRunner(facBinder{fac}, d)
	if err != nil {
		t.Fatalf("装配 Runner 失败: %v", err)
	}
	_, err = r.Run(context.Background(), "run-render", def("w/render", []agents.GraphNode{
		node("a1", agents.GraphNodeAgent, withSlug("x"), withInstr("分析 {{input}}")),
	}, nil), "磁盘告警")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if gotPrompt != "R[a1]分析 {{input}}" {
		t.Fatalf("Render 钩子应收到原始模板并优先：%q", gotPrompt)
	}
}

// TestResumeAfterInterruption 中断（ctx 取消）后同 runID 再跑：已完成节点
// 不重跑（runtime 快照恢复），未完成节点继续——M1「断点续跑走 runtime 快照」
// 的判据（read-only 链迁移后不依赖 bq_chain_resume 锚点的前提）。
func TestResumeAfterInterruption(t *testing.T) {
	var n1Runs, n2Runs atomic.Int64
	entered := make(chan struct{})
	depsFor := func(block bool) wfengine.Deps {
		return wfengine.Deps{
			Agent: func(ctx context.Context, nodeID, slug, _ string) (string, error) {
				switch slug {
				case "n1":
					n1Runs.Add(1)
					return "one", nil
				case "n2":
					n2Runs.Add(1)
					if block {
						close(entered)
						<-ctx.Done()
						return "", ctx.Err()
					}
					return "two", nil
				}
				return "", nil
			},
		}
	}
	fac, err := runtime.NewWorkflow(runtime.WorkflowConfig{})
	if err != nil {
		t.Fatalf("装配 facade 失败: %v", err)
	}
	defer func() { _ = fac.Close() }()
	gdef := def("w/resume", []agents.GraphNode{
		node("n1", agents.GraphNodeAgent, withSlug("n1"), withInstr("a")),
		node("n2", agents.GraphNodeAgent, withSlug("n2"), withInstr("b"), func(n *agents.GraphNode) {
			// terminate：取消错误不得被 continue-on-error 吸收成「成功降级」，
			// 要落到引擎的「取消非终态、快照可续跑」分支。
			n.OnError = agents.ErrPolicyTerminate
		}),
	}, []agents.GraphEdge{edge("n1", "n2", "")})

	// 第一次：n2 阻塞直到取消。
	r1, err := wfengine.NewRunner(facBinder{fac}, depsFor(true))
	if err != nil {
		t.Fatalf("装配 Runner 失败: %v", err)
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, runErr := r1.Run(ctx1, "run-resume", gdef, "x")
		done <- runErr
	}()
	<-entered
	cancel1()
	if runErr := <-done; runErr == nil {
		t.Fatal("取消的执行应返回错误")
	}

	// 第二次：同 runID 续跑——n1 不得重跑，n2 成功。
	r2, err := wfengine.NewRunner(facBinder{fac}, depsFor(false))
	if err != nil {
		t.Fatalf("装配 Runner 失败: %v", err)
	}
	res, err := r2.Run(context.Background(), "run-resume", gdef, "x")
	if err != nil {
		t.Fatalf("续跑应成功: %v", err)
	}
	if res.Status != "succeeded" {
		t.Fatalf("续跑终态应 succeeded：%s", res.Status)
	}
	if n1Runs.Load() != 1 {
		t.Fatalf("已完成节点不得重跑：n1 runs=%d", n1Runs.Load())
	}
	if n2Runs.Load() != 2 {
		t.Fatalf("n2 应执行两次（首次中断 + 续跑）：%d", n2Runs.Load())
	}
}
