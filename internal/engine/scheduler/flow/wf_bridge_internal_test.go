package flow

// wf_bridge_internal_test.go —— 迁移接线（M1）纯判据测试：
// 路由决策、变量路径解析、条件求值、运行身份。
// （节点执行体复用 runAgentNode/runToolNode，其语义由既有用例覆盖；
// 端到端实弹在 43 环境按 wf_engine=readonly 灰度验证。）

import (
	"testing"

	"github.com/yi-nology/goagent-kernel/protocol"
	"github.com/yi-nology/goagent-runtime/workflow"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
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

// TestWFLookup 变量路径解析：节点绑定 → 字段下钻（output/json/result 标记跳过）。
func TestWFLookup(t *testing.T) {
	report, err := workflow.JSON(map[string]any{"summary": "磁盘告警", "severity": "high"})
	if err != nil {
		t.Fatalf("构造 JSON 值失败: %v", err)
	}
	usage, err := workflow.JSON(map[string]any{"usage": 88.5, "status": "warn"})
	if err != nil {
		t.Fatalf("构造 JSON 值失败: %v", err)
	}
	vals := workflow.Values{
		"a1": report,                // agent 报告（JSON）
		"t1": usage,                 // tool 结果（JSON 嵌套）
		"n1": workflow.Number(1.5),  // 数字绑定
		"s1": workflow.String("hi"), // 字符串绑定
	}
	cases := []struct {
		name  string
		parts []string
		want  any
		ok    bool
	}{
		{"报告字段", []string{"a1", "output", "severity"}, "high", true},
		{"tool 嵌套下钻", []string{"t1", "output", "json", "usage"}, 88.5, true},
		{"数字直取", []string{"n1"}, 1.5, true},
		{"字符串直取", []string{"s1"}, "hi", true},
		{"缺节点", []string{"zzz", "output"}, nil, false},
		{"缺字段", []string{"a1", "output", "nope"}, nil, false},
		{"非对象下钻", []string{"s1", "x"}, nil, false},
		{"空路径段", []string{}, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := wfLookup(vals, tc.parts)
			if ok != tc.ok {
				t.Fatalf("wfLookup ok=%v want %v (got=%v)", ok, tc.ok, got)
			}
			if ok && got != tc.want {
				t.Fatalf("wfLookup=%v want %v", got, tc.want)
			}
		})
	}
}

// TestEvalWFWhen 条件求值：变量路径（含 JSON Pointer）与既有四域。
func TestEvalWFWhen(t *testing.T) {
	report, _ := workflow.JSON(map[string]any{"summary": "磁盘告警", "severity": "high"})
	vals := workflow.Values{"a1": report}
	in := workflow.Input{Values: vals}
	st := &contract.ChainRunState{Input: "磁盘告警", Last: &protocol.Report{Confidence: "high", Summary: "磁盘"}}

	if !evalWFWhen(st, agents.ChainWhen{Field: "a1.output.severity", Op: "eq", Value: "high"}, in) {
		t.Fatal("变量路径 eq 应命中")
	}
	if !evalWFWhen(st, agents.ChainWhen{Field: "a1.output.json", Pointer: "/severity", Op: "eq", Value: "high"}, in) {
		t.Fatal("JSON Pointer 应命中")
	}
	if evalWFWhen(st, agents.ChainWhen{Field: "a1.output.severity", Op: "eq", Value: "low"}, in) {
		t.Fatal("不匹配不应命中")
	}
	if !evalWFWhen(st, agents.ChainWhen{Field: "keyword", Value: []string{"磁盘"}}, in) {
		t.Fatal("keyword 判定应命中（既有四域）")
	}
	if !evalWFWhen(st, agents.ChainWhen{Field: "confidence", Op: "eq", Value: "high"}, in) {
		t.Fatal("confidence 判定应命中")
	}
	if evalWFWhen(st, agents.ChainWhen{Field: "nope.output", Op: "eq", Value: "x"}, in) {
		t.Fatal("未解析路径应未命中（不 panic）")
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
