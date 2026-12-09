package flow

// wf_bridge_internal_test.go —— 迁移接线（M1）判据：
// 路由决策 / 变量池条件求值 / 运行身份 / 端到端双路行为探针（锚点复用为试金石）。

import (
	"context"
	"strings"
	"testing"

	"github.com/yi-nology/goagent-kernel/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func wfGraphNode(id, typ string) agents.GraphNode {
	return agents.GraphNode{ID: id, Type: typ}
}

func wfTestChain(nodes []agents.GraphNode, edges []agents.GraphEdge) *agents.ChainDef {
	return &agents.ChainDef{Slug: "workflow/t", Graph: &agents.GraphDef{
		Slug: "workflow/t", Version: agents.GraphVersion, Nodes: nodes, Edges: edges,
	}}
}

// TestRouteWF 路由决策：开关词表 × 只读子集。
func TestRouteWF(t *testing.T) {
	readonly := wfTestChain([]agents.GraphNode{
		wfGraphNode("a1", agents.GraphNodeAgent),
	}, nil)
	readonly.Graph.Nodes[0].Agent = "disk"
	readonly.Graph.Nodes[0].Instruction = "分析"
	approval := wfTestChain([]agents.GraphNode{
		wfGraphNode("ap", agents.GraphNodeApproval),
	}, nil)
	v2 := &agents.ChainDef{Slug: "workflow/v2", Steps: []agents.ChainStep{{Type: "agent"}}}

	cases := []struct {
		name string
		mode string
		ch   *agents.ChainDef
		want bool
	}{
		{"缺省 off", "", readonly, false},
		{"显式 off", "off", readonly, false},
		{"readonly 命中", "readonly", readonly, true},
		{"readonly 大小写/空白容错", "  READONLY ", readonly, true},
		{"未知词表按 off", "enabled", readonly, false},
		{"readonly 但含审批节点", "readonly", approval, false},
		{"readonly 但 v2 树", "readonly", v2, false},
		{"nil 链", "readonly", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := routeWF(tc.mode, tc.ch); got != tc.want {
				t.Fatalf("routeWF(%q)=%v want %v", tc.mode, got, tc.want)
			}
		})
	}
}

// TestEvalWFWhenVars 条件求值 = legacy 变量池口径：sys.* / 节点命名空间 /
// JSON Pointer / 既有四域（report/confidence/has_exec_advice/keyword）。
func TestEvalWFWhenVars(t *testing.T) {
	vars := newGraphVars()
	vars.SetSys("input", "磁盘告警")
	vars.SetNode("n1", "output", map[string]any{"severity": "high", "summary": "磁盘告警"})
	st := &contract.ChainRunState{Input: "磁盘告警", Last: &protocol.Report{Confidence: "high", Summary: "磁盘"}}

	cases := []struct {
		name string
		when agents.ChainWhen
		want bool
	}{
		{"节点命名空间字段", agents.ChainWhen{Field: "n1.output.severity", Op: "eq", Value: "high"}, true},
		{"JSON Pointer", agents.ChainWhen{Field: "n1.output", Pointer: "/severity", Op: "eq", Value: "high"}, true},
		{"keyword 四域", agents.ChainWhen{Field: "keyword", Value: []string{"磁盘"}}, true},
		{"confidence 四域", agents.ChainWhen{Field: "confidence", Op: "eq", Value: "high"}, true},
		{"未解析路径", agents.ChainWhen{Field: "nope.output", Op: "eq", Value: "x"}, false},
		{"值不匹配", agents.ChainWhen{Field: "n1.output.severity", Op: "eq", Value: "low"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evalWFWhenVars(vars, st, tc.when); got != tc.want {
				t.Fatalf("evalWFWhenVars=%v want %v", got, tc.want)
			}
		})
	}
}

// TestWFRunID 运行身份：同链同输入稳定；换输入换身份。
func TestWFRunID(t *testing.T) {
	sess := &model.Session{SessionID: "sess-1"}
	ch := &agents.ChainDef{Slug: "workflow/t"}
	a := wfRunID(sess, ch, "磁盘告警")
	b := wfRunID(sess, ch, "磁盘告警")
	c := wfRunID(sess, ch, "磁盘告警2")
	if a != b {
		t.Fatalf("同输入身份应稳定: %s vs %s", a, b)
	}
	if a == c {
		t.Fatal("换输入应换身份")
	}
	if len(a) < len("sess-1|workflow/t|")+8 {
		t.Fatalf("身份形态不符: %s", a)
	}
}

// TestRunPackChainWFReadonlyIgnoresLegacyAnchor 端到端双路探针：
// 同一夹具/链/输入，仅引擎开关不同——
//
//	legacy（off）：预置的「n1 已完成」续跑锚点生效 ⇒ n1 复用不烧 LLM（calls=1）；
//	readonly    ：wf 路径不读 legacy 锚点，两节点都执行（calls=2），
//	              聚合证据里不得出现锚点里的上轮结论。
//
// 这是「路由确实切换了引擎 + 两条续跑机制互不交叉」的硬证据。
func TestRunPackChainWFReadonlyIgnoresLegacyAnchor(t *testing.T) {
	run := func(t *testing.T, mode string, wantCalls int64) {
		t.Helper()
		s, db, calls := chainResumeFixture(t)
		s.c.Deps().ChainWFEngine = mode
		ctx := context.Background()
		_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
		row := &model.ChainResume{SessionID: "s1", ChainSlug: chainResumeSlug, InputSHA: chainInputHash("同一输入")}
		repo.SetChainResumeNodes(row, []repo.ChainResumeNode{{Path: "n1", Ref: "specialists/memory-analysis",
			Report: `{"agent_name":"specialists/memory-analysis","domain":"内存","symptom":"x","conclusion":"上轮内存结论：RSS 峰值 92%","confidence":"high","summary":"上轮内存分析已完成","scope":"in"}`}})
		_ = repo.SaveChainResume(ctx, db, row)

		sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
		ch := s.c.Deps().Chains[chainResumeSlug]
		rep, err := s.RunPackChain(ctx, sess, "同一输入", "同一输入", ch, false)
		if err != nil || rep == nil {
			t.Fatalf("链应成功收敛（mode=%q）: %v", mode, err)
		}
		if got := calls.Load(); got != wantCalls {
			t.Fatalf("mode=%q calls=%d want %d", mode, got, wantCalls)
		}
		if mode == "readonly" && strings.Contains(protocol.Render(rep), "RSS 峰值 92%") {
			t.Fatal("wf 路径不应复用 legacy 续跑锚点")
		}
		if mode == "" && !strings.Contains(protocol.Render(rep), "RSS 峰值 92%") {
			t.Fatal("legacy 路径应复用锚点结论（对照失效）")
		}
	}
	t.Run("legacy 复用锚点", func(t *testing.T) { run(t, "", 1) })
	t.Run("readonly 忽略锚点", func(t *testing.T) { run(t, "readonly", 2) })
}
