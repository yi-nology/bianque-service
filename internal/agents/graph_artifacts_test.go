package agents

// 产物声明 / 依赖门（M4-D）校验：键形态/重复/图内产者必须在上游/外部产物放行。

import (
	"strings"
	"testing"
)

func TestValidateArtifactKeys(t *testing.T) {
	n := GraphNode{ID: "n1", Type: GraphNodeAgent, Agent: "a", Instruction: "x",
		Produces: []string{"ok.key", "bad key!"}, Needs: []string{"", "ok.key", "ok.key"}}
	probs := strings.Join(validateArtifactKeys(n, "nodes[0](n1)"), ";")
	for _, want := range []string{"produces 键 \"bad key!\" 非法", "needs 含空键", "needs 键 \"ok.key\" 重复"} {
		if !strings.Contains(probs, want) {
			t.Fatalf("缺 %q: %s", want, probs)
		}
	}
}

func TestValidateGraphArtifactGate(t *testing.T) {
	mkCondition := func(id string, produces []string, needs []string) GraphNode {
		return GraphNode{ID: id, Type: GraphNodeAgent, Agent: "a", Instruction: "x",
			Produces: produces, Needs: needs}
	}
	t.Run("图内产者在上游：合法", func(t *testing.T) {
		g := &GraphDef{Slug: "workflow/custom/a", Version: GraphVersion,
			Nodes: []GraphNode{mkCondition("p", []string{"disk.clean"}, nil), mkCondition("c", nil, []string{"disk.clean"})},
			Edges: []GraphEdge{{From: "p", To: "c"}},
		}
		if probs := ValidateGraph(g); len(probs) != 0 {
			t.Fatalf("不应有问题: %v", probs)
		}
	})
	t.Run("图内产者不在上游：依赖门永不满足", func(t *testing.T) {
		g := &GraphDef{Slug: "workflow/custom/a", Version: GraphVersion,
			Nodes: []GraphNode{mkCondition("c", nil, []string{"disk.clean"}), mkCondition("p", []string{"disk.clean"}, nil)},
			Edges: []GraphEdge{{From: "c", To: "p"}},
		}
		probs := strings.Join(ValidateGraph(g), ";")
		if !strings.Contains(probs, "图内产者不在上游") {
			t.Fatalf("应报上游缺失: %v", probs)
		}
	})
	t.Run("无图内产者=外部产物：放行", func(t *testing.T) {
		g := &GraphDef{Slug: "workflow/custom/a", Version: GraphVersion,
			Nodes: []GraphNode{mkCondition("c", nil, []string{"external.report"})},
		}
		if probs := ValidateGraph(g); len(probs) != 0 {
			t.Fatalf("外部产物不应阻断保存: %v", probs)
		}
	})
	t.Run("自产自用：自己不是祖先 ⇒ 阻断", func(t *testing.T) {
		g := &GraphDef{Slug: "workflow/custom/a", Version: GraphVersion,
			Nodes: []GraphNode{mkCondition("c", []string{"x"}, []string{"x"})},
		}
		probs := strings.Join(ValidateGraph(g), ";")
		if !strings.Contains(probs, "图内产者不在上游") {
			t.Fatalf("自产自用应阻断: %v", probs)
		}
	})
}
