package agents

// v2 树 → v3 图 迁移判据（spec 2026-10-22 §5.9）。
//
// 迁移器是一次性工具，但它的产出会**写进用户的模板库**——判错一次就是用户数据
// 被改坏。故判据覆盖：语义等价（并行/分支/透传）、id 稳定性（可重放）、
// 幂等（可重跑）、自洽（转换结果必过图级校验）。

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func migrateTree(t *testing.T, steps []ChainStep) *GraphDef {
	t.Helper()
	g, probs := MigrateChainToGraph(&ChainDef{Slug: "workflow/custom/m", Steps: steps})
	if len(probs) > 0 {
		t.Fatalf("迁移不应有问题: %v", probs)
	}
	return g
}

func edgeSet(g *GraphDef) map[string]string {
	out := map[string]string{}
	for _, e := range g.Edges {
		port := e.Port
		if port == "" {
			port = "out"
		}
		out[e.From+"->"+e.To] = port
	}
	return out
}

func nodeIDs(g *GraphDef) []string {
	out := make([]string, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		out = append(out, n.ID)
	}
	return out
}

// TestMigrateLinear 线性链 → 线性图（节点 + 串联边）。
func TestMigrateLinear(t *testing.T) {
	g := migrateTree(t, []ChainStep{
		{Agent: "specialists/io-analysis", Instruction: "分析 {{input}}"},
		{Type: "notify", Message: "完成"},
	})
	if len(g.Nodes) != 2 {
		t.Fatalf("应得 2 个节点，实际 %d: %v", len(g.Nodes), nodeIDs(g))
	}
	edges := edgeSet(g)
	if edges["n1->n2"] != "out" {
		t.Fatalf("应有 n1→n2 的 out 边，实际 %v", edges)
	}
	if g.Version != GraphVersion {
		t.Fatalf("版本号应为 %d，实际 %d", GraphVersion, g.Version)
	}
}

// TestMigrateCondition condition → condition 节点 + 两条端口边。
func TestMigrateCondition(t *testing.T) {
	g := migrateTree(t, []ChainStep{
		{Agent: "specialists/io-analysis", Instruction: "分析"},
		{
			Type: "condition",
			When: &ChainWhen{Field: "confidence", Op: "eq", Value: "low"},
			Then: []ChainStep{{Type: "approval", Prompt: "继续？"}},
			Else: []ChainStep{{Type: "notify", Message: "跳过"}},
		},
	})
	edges := edgeSet(g)
	if edges["n2->n2_then_1"] != "then" {
		t.Fatalf("then 分支应接在 port=then 上，实际 %v", edges)
	}
	if edges["n2->n2_else_1"] != GraphCaseDefault {
		t.Fatalf("else 分支应接在 port=default 上，实际 %v", edges)
	}
	// condition 节点的 cases：then=原判定 + default 兜底。
	var cond *GraphNode
	for i := range g.Nodes {
		if g.Nodes[i].Type == GraphNodeCondition {
			cond = &g.Nodes[i]
		}
	}
	if cond == nil {
		t.Fatalf("应有 condition 节点，实际 %v", nodeIDs(g))
	}
	if len(cond.Cases) != 2 || cond.Cases[0].ID != "then" || cond.Cases[1].ID != GraphCaseDefault {
		t.Fatalf("cases 应为 [then, default]，实际 %+v", cond.Cases)
	}
	if cond.Cases[0].When == nil || cond.Cases[0].When.Field != "n1.output.confidence" {
		t.Fatalf("then case 应改写为唯一上游路径（v2 短名已退役），实际 %+v", cond.Cases[0].When)
	}
}

// TestMigrateParallel parallel → 不落节点，多出边（发散）+ 多入边（汇聚）。
func TestMigrateParallel(t *testing.T) {
	g := migrateTree(t, []ChainStep{
		{Agent: "specialists/io-analysis", Instruction: "分析"},
		{
			Type: "parallel",
			Branches: []ChainBranch{
				{Name: "磁盘", Steps: []ChainStep{{Type: "tool", Tool: "ask-ops.get_disk"}}},
				{Name: "内存", Steps: []ChainStep{{Type: "tool", Tool: "ask-ops.get_mem"}}},
			},
		},
		{Type: "notify", Message: "完成"},
	})
	// 四个节点：agent + 两个分支工具 + 收尾 notify（parallel 本身**不落节点**）。
	if len(g.Nodes) != 4 {
		t.Fatalf("应得 4 个节点（parallel 不落节点），实际 %d: %v", len(g.Nodes), nodeIDs(g))
	}
	for _, id := range nodeIDs(g) {
		if strings.Contains(id, "branch") == false && id == "n2" {
			t.Fatalf("parallel 节点不应落节点（不应出现 n2），实际 %v", nodeIDs(g))
		}
	}
	edges := edgeSet(g)
	if edges["n1->n2_branch_1_1"] != "out" || edges["n1->n2_branch_2_1"] != "out" {
		t.Fatalf("上游应多出边指向各分支首节点（发散），实际 %v", edges)
	}
	if edges["n2_branch_1_1->n3"] != "out" || edges["n2_branch_2_1->n3"] != "out" {
		t.Fatalf("各分支末节点应多出边指向下游（汇聚），实际 %v", edges)
	}
}

// TestMigrateEmptyConditionPassesThrough 空分支 condition → 透传（不落节点）。
//
// 这条最容易错：图模型里一个无出边的 condition 会把链**截断**（分支走完就停），
// 而 v2 的语义是「无条件通过，链继续」——转换错了就是「链跑到一半停了」。
func TestMigrateEmptyConditionPassesThrough(t *testing.T) {
	g := migrateTree(t, []ChainStep{
		{Agent: "specialists/io-analysis", Instruction: "分析"},
		{Type: "condition", When: &ChainWhen{Field: "confidence", Op: "eq", Value: "low"}},
		{Type: "notify", Message: "完成"},
	})
	if len(g.Nodes) != 2 {
		t.Fatalf("空分支 condition 不应落节点，应得 2 个节点，实际 %d: %v", len(g.Nodes), nodeIDs(g))
	}
	edges := edgeSet(g)
	// 透传后 condition 的位置留空（id 由路径派生 ⇒ 序号有洞但可重放）：
	// 节点是 n1（agent）与 n3（notify，路径序号 2）。
	if edges["n1->n3"] != "out" {
		t.Fatalf("应直接串起来（跳过空 condition 槽），实际 %v", edges)
	}
}

// TestMigrateIsIdempotent 幂等：已是图模型的链再迁一次原样返回。
func TestMigrateIsIdempotent(t *testing.T) {
	g := migrateTree(t, []ChainStep{{Agent: "specialists/io-analysis", Instruction: "分析"}})
	def := &ChainDef{Slug: "workflow/custom/m", Graph: g}
	again, probs := MigrateChainToGraph(def)
	if len(probs) > 0 {
		t.Fatalf("幂等重迁不应有问题: %v", probs)
	}
	if again != g {
		t.Fatalf("幂等重迁应原样返回同一图")
	}
}

// TestMigrateIsReplayable 可重放：同一棵树两次转换结果逐字一致。
func TestMigrateIsReplayable(t *testing.T) {
	steps := []ChainStep{
		{Agent: "specialists/io-analysis", Instruction: "分析"},
		{Type: "condition", When: &ChainWhen{Field: "confidence", Op: "eq", Value: "low"},
			Then: []ChainStep{{Type: "approval", Prompt: "继续？"}}},
		{Type: "parallel", Branches: []ChainBranch{
			{Steps: []ChainStep{{Type: "tool", Tool: "ask-ops.get_disk"}}},
			{Steps: []ChainStep{{Type: "tool", Tool: "ask-ops.get_mem"}}},
		}},
	}
	g1 := migrateTree(t, steps)
	g2 := migrateTree(t, steps)
	y1, _ := yaml.Marshal(g1)
	y2, _ := yaml.Marshal(g2)
	if string(y1) != string(y2) {
		t.Fatalf("两次转换结果应逐字一致:\n%s\n---\n%s", y1, y2)
	}
}

// TestMigrateLeadingParallelProducesMultiRootGraph 链首是 parallel ⇒ 迁成**多入口图**。
//
// ⚠️ 这条用例**改写过**：原断言是「链首 parallel ⇒ 报『入口节点不唯一』」——
// 那条规则挡住了沉淀通道（草稿必然被自家退役闸门拒 ⇒ 功能对任何多专家会话不可用，
// 见台账 §8.69）。批次四百三十一（用户拍板方案 B）后：多入口 = 并行起跑，是
// v2「链首并行」的**图模型表达** ⇒ 迁得动，且迁移结果必过图级校验。
func TestMigrateLeadingParallelProducesMultiRootGraph(t *testing.T) {
	g, probs := MigrateChainToGraph(&ChainDef{Slug: "workflow/custom/m", Steps: []ChainStep{
		{Type: "parallel", Branches: []ChainBranch{
			{Steps: []ChainStep{{Type: "tool", Tool: "ask-ops.get_disk"}}},
			{Steps: []ChainStep{{Type: "tool", Tool: "ask-ops.get_mem"}}},
		}},
	}})
	if len(probs) > 0 {
		t.Fatalf("链首 parallel 应迁成多入口图（并行起跑），实际: %v", probs)
	}
	if g == nil || len(g.Nodes) != 2 {
		t.Fatalf("应迁出 2 个节点（两个分支首节点），实际: %+v", g)
	}
	byID := map[string]GraphNode{}
	for _, n := range g.Nodes {
		byID[n.ID] = n
	}
	roots := graphRoots(g, byID)
	if len(roots) != 2 {
		t.Fatalf("两个分支首节点应各自成为入口（并行起跑），实际 roots=%v", roots)
	}
}

// TestMigrateResultPassesGraphValidation 转换结果必过图级校验（两源一条法律）。
func TestMigrateResultPassesGraphValidation(t *testing.T) {
	g := migrateTree(t, []ChainStep{
		{Agent: "specialists/io-analysis", Instruction: "分析"},
		{Type: "condition", When: &ChainWhen{Field: "confidence", Op: "eq", Value: "low"},
			Then: []ChainStep{{Type: "approval", Prompt: "继续？"}},
			Else: []ChainStep{{Type: "notify", Message: "跳过"}}},
	})
	if probs := ValidateGraph(g); len(probs) > 0 {
		t.Fatalf("转换结果应通过图级校验，实际: %v", probs)
	}
	// YAML 往返：写出的 YAML 必须能被解析回同一张图（迁移器要把它写进模板库）。
	raw, err := yaml.Marshal(g)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	back, err := ParseChainDefYAML(raw)
	if err != nil {
		t.Fatalf("回读失败: %v", err)
	}
	if back == nil || back.Graph == nil {
		t.Fatalf("回读应得到图模型")
	}
	if len(back.Graph.Nodes) != len(g.Nodes) || len(back.Graph.Edges) != len(g.Edges) {
		t.Fatalf("往返后节点/边数不符: %d/%d vs %d/%d",
			len(back.Graph.Nodes), len(back.Graph.Edges), len(g.Nodes), len(g.Edges))
	}
}
