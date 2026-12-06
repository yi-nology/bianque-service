package agents

// 边级条件/兜底校验（#27）：判定域与 condition case 同一套；condition 节点不得
// 叠边级判定；when/default 互斥。

import (
	"strings"
	"testing"
)

func edgeCondBase() *GraphDef {
	return &GraphDef{
		Slug: "workflow/custom/edge-cond", Version: 3,
		Nodes: []GraphNode{
			{ID: "n1", Type: GraphNodeAgent, Agent: "specialists/io-analysis", Instruction: "分析"},
			{ID: "n2", Type: GraphNodeNotify, Message: "低"},
			{ID: "n3", Type: GraphNodeNotify, Message: "兜底"},
		},
		Edges: []GraphEdge{
			{From: "n1", To: "n2", When: &ChainWhen{Field: "n1.output.confidence", Op: "eq", Value: "low"}},
			{From: "n1", To: "n3", Default: true},
		},
	}
}

func TestValidateGraphEdgeConditions(t *testing.T) {
	if probs := ValidateGraph(edgeCondBase()); len(probs) != 0 {
		t.Fatalf("合法边条件不应报错: %v", probs)
	}
	g := edgeCondBase()
	g.Edges[0].Default = true
	if probs := strings.Join(ValidateGraph(g), ";"); !strings.Contains(probs, "when 与 default 互斥") {
		t.Fatalf("when+default 应立红: %s", probs)
	}
	g = edgeCondBase()
	g.Edges[0].When = &ChainWhen{Field: "confidence", Op: "eq", Value: "low"}
	if probs := strings.Join(ValidateGraph(g), ";"); !strings.Contains(probs, "必须引用变量路径") {
		t.Fatalf("短名判定域应立红: %s", probs)
	}
	// condition 节点：分支走 case/port，不得再叠边级 when/default。
	g = &GraphDef{
		Slug: "workflow/custom/edge-cond2", Version: 3,
		Nodes: []GraphNode{
			{ID: "c1", Type: GraphNodeCondition, Cases: []GraphCase{{ID: "low", When: &ChainWhen{Field: "input", Op: "eq", Value: "x"}}, {ID: "default"}}},
			{ID: "n2", Type: GraphNodeNotify},
		},
		Edges: []GraphEdge{{From: "c1", To: "n2", Port: "low", When: &ChainWhen{Field: "input", Op: "eq", Value: "x"}}},
	}
	if probs := strings.Join(ValidateGraph(g), ";"); !strings.Contains(probs, "port/case 表达分支") {
		t.Fatalf("condition 节点边级 when 应立红: %s", probs)
	}
}
