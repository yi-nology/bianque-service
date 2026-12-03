package agents

// 子链节点（M4-C）保存期校验：slug 形态 / 自环 / 跨链环 / 深度 / 未装配。

import (
	"strings"
	"testing"
)

func chainGraph(slug string, refs ...string) *GraphDef {
	g := &GraphDef{Slug: slug, Version: GraphVersion}
	for i, r := range refs {
		g.Nodes = append(g.Nodes, GraphNode{
			ID: "sub" + string(rune('a'+i)), Type: GraphNodeChain, Chain: r,
		})
	}
	if len(g.Nodes) == 0 {
		g.Nodes = []GraphNode{{ID: "n1", Type: GraphNodeCondition,
			Cases: []GraphCase{{ID: GraphCaseDefault}}}}
	}
	return g
}

func TestValidChainRefSlug(t *testing.T) {
	ok := []string{"workflow/custom/demo", "workflow/kylin-insight", "workflow/a.b_c-d"}
	for _, s := range ok {
		if !ValidChainRefSlug(s) {
			t.Fatalf("%q 应合法", s)
		}
	}
	bad := []string{"", "kylin-insight", "workflow/", "workflow/Bad", "workflow/a b", "/workflow/x"}
	for _, s := range bad {
		if ValidChainRefSlug(s) {
			t.Fatalf("%q 应非法", s)
		}
	}
}

func TestValidateChainRefs(t *testing.T) {
	resolver := func(m map[string]*GraphDef) func(string) (*GraphDef, bool) {
		return func(slug string) (*GraphDef, bool) {
			g, ok := m[slug]
			return g, ok
		}
	}

	t.Run("自环", func(t *testing.T) {
		probs := ValidateChainRefs(chainGraph("workflow/custom/a", "workflow/custom/a"), resolver(nil), 0)
		if len(probs) != 1 || !strings.Contains(probs[0], "递归环") {
			t.Fatalf("应报自环: %v", probs)
		}
	})

	t.Run("跨链环", func(t *testing.T) {
		b := chainGraph("workflow/custom/b", "workflow/custom/a")
		m := map[string]*GraphDef{"workflow/custom/b": b}
		probs := ValidateChainRefs(chainGraph("workflow/custom/a", "workflow/custom/b"), resolver(m), 0)
		found := false
		for _, p := range probs {
			if strings.Contains(p, "递归环") && strings.Contains(p, "workflow/custom/a → workflow/custom/b → workflow/custom/a") {
				found = true
			}
		}
		if !found {
			t.Fatalf("应报跨链环 a→b→a: %v", probs)
		}
	})

	t.Run("未装配", func(t *testing.T) {
		probs := ValidateChainRefs(chainGraph("workflow/custom/a", "workflow/custom/missing"), resolver(nil), 0)
		if len(probs) != 1 || !strings.Contains(probs[0], "不在当前装配") {
			t.Fatalf("应报未装配: %v", probs)
		}
	})

	t.Run("深度超限", func(t *testing.T) {
		m := map[string]*GraphDef{}
		for i := 0; i < 4; i++ {
			next := "workflow/custom/c" + string(rune('0'+i))
			m[next] = chainGraph(next, "workflow/custom/c"+string(rune('0'+i+1)))
		}
		// 末端引用不存在也无妨：深度先于解析拦截。
		probs := ValidateChainRefs(chainGraph("workflow/custom/c0", "workflow/custom/c1"), resolver(m), 2)
		found := false
		for _, p := range probs {
			if strings.Contains(p, "深度超上限") {
				found = true
			}
		}
		if !found {
			t.Fatalf("应报深度超限: %v", probs)
		}
	})

	t.Run("合法嵌套", func(t *testing.T) {
		child := chainGraph("workflow/custom/child")
		m := map[string]*GraphDef{"workflow/custom/child": child}
		probs := ValidateChainRefs(chainGraph("workflow/custom/parent", "workflow/custom/child"), resolver(m), 0)
		if len(probs) != 0 {
			t.Fatalf("合法嵌套不应有问题: %v", probs)
		}
	})
}

func TestValidateGraphChainNode(t *testing.T) {
	mk := func(n GraphNode, slug string) []string {
		g := &GraphDef{Slug: slug, Version: GraphVersion, Nodes: []GraphNode{n}}
		return ValidateGraph(g)
	}
	if probs := mk(GraphNode{ID: "n1", Type: GraphNodeChain}, "workflow/custom/a"); len(probs) == 0 || !strings.Contains(strings.Join(probs, ";"), "缺 chain") {
		t.Fatalf("缺 chain 应报: %v", probs)
	}
	if probs := mk(GraphNode{ID: "n1", Type: GraphNodeChain, Chain: "bad slug"}, "workflow/custom/a"); len(probs) == 0 || !strings.Contains(strings.Join(probs, ";"), "slug") {
		t.Fatalf("非法 slug 应报: %v", probs)
	}
	if probs := mk(GraphNode{ID: "n1", Type: GraphNodeChain, Chain: "workflow/custom/a"}, "workflow/custom/a"); len(probs) == 0 || !strings.Contains(strings.Join(probs, ";"), "不能引用自身") {
		t.Fatalf("自环应报: %v", probs)
	}
}
