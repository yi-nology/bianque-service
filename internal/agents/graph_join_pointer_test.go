package agents

import (
	"strings"
	"testing"
)

// 图模型 #27 增量：join 汇聚规则与 JSON Pointer 判定域的校验面。
func TestValidateGraphJoinRule(t *testing.T) {
	base := func(join string) *GraphDef {
		n := GraphNode{ID: "n1", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "x"}
		n.Join = join
		return &GraphDef{Version: GraphVersion, Slug: "workflow/t",
			Nodes: []GraphNode{n, {ID: "n2", Type: GraphNodeNotify, Message: "x"}},
			Edges: []GraphEdge{{From: "n1", To: "n2"}}}
	}
	for _, ok := range []string{"", GraphJoinAll, GraphJoinAny} {
		if probs := ValidateGraph(base(ok)); len(probs) != 0 {
			t.Fatalf("join=%q 应通过，实际 %v", ok, probs)
		}
	}
	probs := ValidateGraph(base("most"))
	found := false
	for _, p := range probs {
		if strings.Contains(p, "非法 join") {
			found = true
		}
	}
	if !found {
		t.Fatalf("非法 join 应报错，实际 %v", probs)
	}
}

func TestValidateGraphWhenPointer(t *testing.T) {
	cases := []struct {
		name    string
		when    ChainWhen
		wantErr bool
	}{
		{name: "变量路径无指针", when: ChainWhen{Field: "n1.output.confidence", Op: "eq", Value: "high"}},
		{name: "变量路径+指针", when: ChainWhen{Field: "n1.output.json", Pointer: "/severity", Op: "eq", Value: "high"}},
		{name: "report+指针", when: ChainWhen{Field: "report", Pointer: "/severity", Op: "eq", Value: "high"}},
		{name: "report 无指针", when: ChainWhen{Field: "report", Op: "eq", Value: "high"}, wantErr: true},
		{name: "指针缺斜杠", when: ChainWhen{Field: "n1.output.json", Pointer: "severity", Op: "eq", Value: "high"}, wantErr: true},
		{name: "非法 op", when: ChainWhen{Field: "n1.output.json", Pointer: "/severity", Op: "gt", Value: 1}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ValidateGraphWhen(tc.when)
			if (got != "") != tc.wantErr {
				t.Fatalf("err=%q wantErr=%v", got, tc.wantErr)
			}
		})
	}
}
