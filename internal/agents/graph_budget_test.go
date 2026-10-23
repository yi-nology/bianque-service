package agents

import (
	"strings"
	"testing"
)

// ─────────────────────────────────────────────────────────────────────────────
// 图预算判据（批次四百二十）
//
// # 背景
//
// 图模型有两套预算：**节点数**与**层数（拓扑深度）**。此前它们在两个时期各有一份
// 口径，且**互不知情**：
//
//	校验期：节点数写死 GraphNodeMax=20；层数**完全没有检查**。
//	执行期：节点数读 conf chain.max_graph_nodes（缺省 64）；层数读 conf
//	        chain.max_graph_depth（缺省 16）。
//
// ⇒ 三个用户可感知的后果：
//  ① 配大了对**保存面无效**（校验期仍按 20 拒）；
//  ② 配小了 ⇒ **保存全绿、运行腰斩**，且运行报错里的数字与保存期说的对不上；
//  ③ 层数这条**真正会腰斩运行的**限制，在保存期**完全隐形**（17 层图能存能过）。
//
// ⇒ 现在校验期与执行期**共用同一份预算**（GraphBudget），两侧数字必然一致。

// TestValidateGraphDetectsDepthOverBudget：层数超预算要在**校验期**报出来。
//
// ⭐ 判据要点名「层数」——只报「超上限」的话，用户不知道是节点数还是层数。
func TestValidateGraphDetectsDepthOverBudget(t *testing.T) {
	g := &GraphDef{
		Slug: "workflow/custom/deep", Name: "deep", Version: GraphVersion,
		Nodes: []GraphNode{
			{ID: "n1", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活"},
			{ID: "n2", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活"},
			{ID: "n3", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活"},
		},
		Edges: []GraphEdge{
			{From: "n1", To: "n2"},
			{From: "n2", To: "n3"},
		},
	}
	// 缺省预算（层数 16）：3 层 ⇒ 放行。
	if probs := ValidateGraph(g); hasIssueContaining(probs, "层数") {
		t.Fatalf("3 层图在缺省层数预算下不应报层数问题，实际: %v", probs)
	}
	// 层数预算收到 2 ⇒ 3 层图超限 ⇒ 必须报。
	probs := ValidateGraphWithBudget(g, GraphBudget{MaxDepth: 2})
	if !hasIssueContaining(probs, "层数") {
		t.Fatalf("层数超预算应报问题，实际: %v", probs)
	}
	if !hasIssueContaining(probs, "超上限 2") {
		t.Fatalf("问题文案应含实际上限（超上限 2），实际: %v", probs)
	}
}

// TestValidateGraphBudgetNodesIsConfigurable：节点数上限可配（配大了能存进去）。
//
// ⭐ 这条钉住「配大了对保存面无效」那个后果被修掉了：25 节点图在缺省 20 下被拒，
// 配 30 后必须放行。
func TestValidateGraphBudgetNodesIsConfigurable(t *testing.T) {
	nodes := make([]GraphNode, 0, 25)
	edges := make([]GraphEdge, 0, 24)
	for i := 1; i <= 25; i++ {
		nodes = append(nodes, GraphNode{
			ID: "n" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Type: GraphNodeAgent,
			Agent: "specialists/x", Instruction: "干活",
		})
	}
	for i := 1; i < 25; i++ {
		edges = append(edges, GraphEdge{From: nodes[i-1].ID, To: nodes[i].ID})
	}
	g := &GraphDef{Slug: "workflow/custom/big", Name: "big", Version: GraphVersion, Nodes: nodes, Edges: edges}
	// 缺省 20 ⇒ 25 节点被拒。
	if probs := ValidateGraph(g); !hasIssueContaining(probs, "节点总数 25 超上限 20") {
		t.Fatalf("缺省预算下 25 节点应被拒，实际: %v", probs)
	}
	// 配 30 ⇒ 放行（配置对保存面生效）。
	probs := ValidateGraphWithBudget(g, GraphBudget{MaxNodes: 30})
	if hasIssueContaining(probs, "节点总数") {
		t.Fatalf("预算配 30 后 25 节点应放行，实际: %v", probs)
	}
}

// TestValidateGraphBudgetZeroFallsBackToDefaults：预算零值取缺省常量
// （0 = 缺省，而不是「上限 0 ⇒ 什么都拒」）。
func TestValidateGraphBudgetZeroFallsBackToDefaults(t *testing.T) {
	b := GraphBudget{}.Normalize()
	if b.MaxNodes != GraphNodeMax || b.MaxDepth != GraphDepthMax {
		t.Fatalf("零值预算应取缺省常量（%d/%d），实际 %d/%d", GraphNodeMax, GraphDepthMax, b.MaxNodes, b.MaxDepth)
	}
	// 负值同样回落缺省（写了不生效的静默失败要避免）。
	b = GraphBudget{MaxNodes: -5, MaxDepth: -1}.Normalize()
	if b.MaxNodes != GraphNodeMax || b.MaxDepth != GraphDepthMax {
		t.Fatalf("负值预算应回落缺省，实际 %d/%d", b.MaxNodes, b.MaxDepth)
	}
}

// TestGraphDepthMatchesLongestPath：深度 = 最长路径节点数（不是节点总数）。
//
// ⭐ 这是「深度口径与执行期波次调度一致」的判据：执行期按最长路径分层，
// 校验期若按别的口径算，两边会打架（保存说 16 层、运行按 5 层腰斩）。
func TestGraphDepthMatchesLongestPath(t *testing.T) {
	// 菱形：n1 → n2 → n4，n1 → n3 → n4 ⇒ 最长路径 = 3 层（n1,n2,n4）。
	g := &GraphDef{
		Nodes: []GraphNode{
			{ID: "n1"}, {ID: "n2"}, {ID: "n3"}, {ID: "n4"},
		},
		Edges: []GraphEdge{
			{From: "n1", To: "n2"},
			{From: "n1", To: "n3"},
			{From: "n2", To: "n4"},
			{From: "n3", To: "n4"},
		},
	}
	if got := graphDepth(g); got != 3 {
		t.Fatalf("菱形图深度应为 3（最长路径），实际 %d", got)
	}
	// 链式 5 节点 ⇒ 5 层。
	g2 := &GraphDef{
		Nodes: []GraphNode{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}},
		Edges: []GraphEdge{
			{From: "a", To: "b"}, {From: "b", To: "c"},
			{From: "c", To: "d"}, {From: "d", To: "e"},
		},
	}
	if got := graphDepth(g2); got != 5 {
		t.Fatalf("链式 5 节点深度应为 5，实际 %d", got)
	}
	// 环图 ⇒ 深度无定义（返回 0；环检测另行报错）。
	g3 := &GraphDef{
		Nodes: []GraphNode{{ID: "a"}, {ID: "b"}},
		Edges: []GraphEdge{{From: "a", To: "b"}, {From: "b", To: "a"}},
	}
	if got := graphDepth(g3); got != 0 {
		t.Fatalf("环图深度应无定义（0），实际 %d", got)
	}
	// 深度超限文案要点名「层数」。
	g4 := &GraphDef{
		Nodes: []GraphNode{{ID: "a"}, {ID: "b"}, {ID: "c"}},
		Edges: []GraphEdge{{From: "a", To: "b"}, {From: "b", To: "c"}},
	}
	probs := ValidateGraphWithBudget(g4, GraphBudget{MaxDepth: 1})
	if !hasIssueContaining(probs, "层数") {
		t.Fatalf("深度超限文案应点名层数，实际: %v", probs)
	}
	if !strings.Contains(strings.Join(probs, ";"), "超上限 1") {
		t.Fatalf("深度超限文案应含实际上限，实际: %v", probs)
	}
}
