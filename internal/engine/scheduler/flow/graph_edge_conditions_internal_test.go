package flow

// 边级条件/兜底（#27）：上一步产出命中 when 的边才激活；default 仅当同端口无
// 条件边命中时激活。用假执行器 + 真 SQLite 验调度语义（跳过的分支要留痕）。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func edgeCondGraph() *agents.GraphDef {
	return &agents.GraphDef{
		Slug: "workflow/custom/edge-cond", Version: 3,
		Nodes: []agents.GraphNode{
			{ID: "n1", Type: "agent", Agent: "specialists/io-analysis"},
			{ID: "n2", Type: "notify", Message: "低置信度分支"},
			{ID: "n3", Type: "notify", Message: "兜底分支"},
		},
		Edges: []agents.GraphEdge{
			{From: "n1", To: "n2", When: &agents.ChainWhen{Field: "n1.output.confidence", Op: "eq", Value: "low"}},
			{From: "n1", To: "n3", Default: true},
		},
	}
}

func TestGraphEdgeConditionSelectsBranch(t *testing.T) {
	f := newGraphFixture(t, edgeCondGraph())
	f.behavior["n1"] = graphFakeBehavior{report: &protocol.Report{Confidence: "low"}}
	if _, err := f.run(t, edgeCondGraph()); err != nil {
		t.Fatalf("run: %v", err)
	}
	exec := map[string]bool{}
	for _, id := range f.executedNodes() {
		exec[id] = true
	}
	if !exec["n2"] || exec["n3"] {
		t.Fatalf("confidence=low 应走 n2、跳过 n3: %v", f.executedNodes())
	}
	// 跳过的分支必须留痕（环节行 agent slug 是节点类型而非 id，数量判据足够）。
	if skipped := f.skippedStepIDs(t); len(skipped) != 1 {
		t.Fatalf("应恰有 1 条跳过留痕: %v", skipped)
	}
}

func TestGraphEdgeDefaultFiresWhenNoCondition(t *testing.T) {
	f := newGraphFixture(t, edgeCondGraph())
	f.behavior["n1"] = graphFakeBehavior{report: &protocol.Report{Confidence: "high"}}
	if _, err := f.run(t, edgeCondGraph()); err != nil {
		t.Fatalf("run: %v", err)
	}
	exec := map[string]bool{}
	for _, id := range f.executedNodes() {
		exec[id] = true
	}
	if !exec["n3"] || exec["n2"] {
		t.Fatalf("confidence=high 应走兜底 n3、跳过 n2: %v", f.executedNodes())
	}
}
