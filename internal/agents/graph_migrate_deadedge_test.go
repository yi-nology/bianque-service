package agents

import (
	"testing"
)

// ─────────────────────────────────────────────────────────────────────────────
// 迁移器判据（批次四百二十）：else 空分支的 default 出边
//
// # 背景
//
// v2 树模型的 condition 有 then / else 两个分支。**else 为空**是现实存在的形态
// （生产存量模板与迁移夹具都有）。v2 语义：条件不成立 ⇒ 走 else（空）⇒ **继续
// 往下走**。
//
// 图模型把分支表达放在**边上**（edge.port）：condition 按命中的 case id 激活对应
// 端口的出边。default case 若**没有出边** ⇒ 该 case 命中时无人监听 ⇒ AND 汇聚
// 判定不满足 ⇒ 下游被 skip ⇒ **链静默截断**（没有 error、没有 abort、终报显示
// 「跑完了」）。
//
// ⇒ 迁移器必须把「else 空 = 继续往下走」表达成「default case 连到后续节点」。
// 这条规则在批次四百二十 由死边族校验（case 无出边 ⇒ 报问题）暴露出来：
// 迁移器此前只译 then 分支，else 空 ⇒ default case 无出边 ⇒ **迁出来的图非法**。
//
// ⭐ 判据要点名「default 连到了谁」——只断言「有 default 出边」的话，
// 迁移器随便连一条（比如连回自己）也照样绿。

// TestMigrateElseEmptyConditionLinksDefaultToNext：else 空的 condition ⇒
// default case 连到**后续节点**（v2「继续往下走」语义）。
func TestMigrateElseEmptyConditionLinksDefaultToNext(t *testing.T) {
	steps := []ChainStep{
		{Agent: "specialists/io-analysis", Instruction: "分析"},
		{Type: "condition", When: &ChainWhen{Field: "confidence", Op: "eq", Value: "low"},
			Then: []ChainStep{{Type: "approval", Prompt: "继续？"}}},
		{Agent: "specialists/report", Instruction: "汇总"},
	}
	g, probs := MigrateChainToGraph(&ChainDef{Slug: "workflow/custom/m", Steps: steps})
	if len(probs) > 0 {
		t.Fatalf("迁移不应有问题: %v", probs)
	}
	// 找到 condition 节点与后续节点。
	var condID, nextID string
	for _, n := range g.Nodes {
		if n.GraphNodeType() == GraphNodeCondition {
			condID = n.ID
		}
	}
	for _, n := range g.Nodes {
		if n.ID != condID && n.GraphNodeType() == GraphNodeAgent && n.Instruction == "汇总" {
			nextID = n.ID
		}
	}
	if condID == "" || nextID == "" {
		t.Fatalf("应同时存在 condition 节点与后续 agent 节点，实际节点: %+v", g.Nodes)
	}
	// default 端口必须有一条边指向后续节点。
	found := false
	for _, e := range g.Edges {
		if e.From == condID && e.Port == GraphCaseDefault && e.To == nextID {
			found = true
		}
	}
	if !found {
		t.Fatalf("default 分支应连到后续节点 %s（v2 else 空 = 继续往下走），实际边: %+v", nextID, g.Edges)
	}
}

// TestMigrateElseEmptyConditionTailIsRejected：链尾 else 空 condition ⇒ 报问题。
func TestMigrateElseEmptyConditionTailIsRejected(t *testing.T) {
	steps := []ChainStep{
		{Agent: "specialists/io-analysis", Instruction: "分析"},
		{
			Type: "condition",
			When: &ChainWhen{Field: "confidence", Op: "eq", Value: "low"},
			Then: []ChainStep{{Type: "approval", Prompt: "继续？"}},
		},
	}
	g, probs := MigrateChainToGraph(&ChainDef{Slug: "workflow/custom/tail", Steps: steps})
	if len(probs) == 0 {
		t.Fatalf("链尾 else 空 condition ⇒ default 无出边 ⇒ 应报问题（否则迁出的图运行期会静默截断），实际图: %+v", g)
	}
	if !hasIssueContaining(probs, "default") {
		t.Fatalf("问题清单应点名 default case，实际: %v", probs)
	}
}
