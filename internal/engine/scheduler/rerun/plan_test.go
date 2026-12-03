package rerun

import (
	"errors"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// linear a→b→c 的节点表（依赖从边推）。
func linear() []Node {
	return []Node{
		{ID: "a"},
		{ID: "b", DependsOn: []string{"a"}},
		{ID: "c", DependsOn: []string{"b"}},
	}
}

func allDone() map[string]string {
	return map[string]string{"a": "succeeded", "b": "succeeded", "c": "succeeded"}
}

func eq(t *testing.T, name string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %v want %v", name, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: got %v want %v", name, got, want)
		}
	}
}

// Force 不级联：只把目标重新纳入执行，后继完成记录仍算可信。
func TestForceRunNoCascade(t *testing.T) {
	p, err := Build(Request{Nodes: linear(), NodeStatus: allDone(), RunStatus: "succeeded", Target: "b", Mode: ModeForce})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Run", p.Run, []string{"b"})
	eq(t, "Skip", p.Skip, []string{"a", "c"})
	eq(t, "Reopened", p.Reopened, nil)
	if p.Blocked {
		t.Fatal("Force 不应阻塞")
	}
}

// Reopen 级联：目标+其后继一起重开，前驱保留。
func TestReopenCascades(t *testing.T) {
	p, err := Build(Request{Nodes: linear(), NodeStatus: allDone(), RunStatus: "succeeded", Target: "b", Mode: ModeReopen})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Run", p.Run, []string{"b", "c"})
	eq(t, "Skip", p.Skip, []string{"a"})
	eq(t, "Reopened", p.Reopened, []string{"b", "c"})
}

// 末节点 Reopen：只自己重开。
func TestReopenLeaf(t *testing.T) {
	p, err := Build(Request{Nodes: linear(), NodeStatus: allDone(), RunStatus: "succeeded", Target: "c", Mode: ModeReopen})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Run", p.Run, []string{"c"})
	eq(t, "Skip", p.Skip, []string{"a", "b"})
	eq(t, "Reopened", p.Reopened, []string{"c"})
}

// 完成态口径：skipped 也算已结算（条件分支的另一条路不跑，不是失序）。
func TestSkippedCountsAsSettled(t *testing.T) {
	nodes := []Node{{ID: "a"}, {ID: "b", DependsOn: []string{"a"}}, {ID: "c", DependsOn: []string{"a"}}}
	p, err := Build(Request{
		Nodes:      nodes,
		NodeStatus: map[string]string{"a": "succeeded", "b": "skipped", "c": "succeeded"},
		RunStatus:  "succeeded", Target: "c", Mode: ModeForce,
	})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Run", p.Run, []string{"c"})
	eq(t, "Skip", p.Skip, []string{"a", "b"})
	if len(p.Anomalies) != 0 {
		t.Fatalf("skipped 作为已结算不应报失序: %+v", p.Anomalies)
	}
}

// failed 节点不在 Done：目标之外未结算的节点照样进 Run。
func TestFailedNodeInRun(t *testing.T) {
	p, err := Build(Request{
		Nodes:      linear(),
		NodeStatus: map[string]string{"a": "succeeded", "b": "failed", "c": "skipped"},
		RunStatus:  "failed", Target: "a", Mode: ModeForce,
	})
	if err != nil {
		t.Fatal(err)
	}
	// b 未结算 ⇒ 不在 Done；c 依赖 b ⇒ 可信性闭包判 c 不可信（即使它记了 skipped）。
	// a 被 Force 重跑；最终 Run 覆盖 a、b、c。
	if len(p.Run) != 3 {
		t.Fatalf("Run=%v（a 强制 + b 未结算 + c 依赖不满足 ⇒ 全跑）", p.Run)
	}
}

// 根节点必须 Isolated：混图里根不依赖图内更早的节点。
func TestRootIsolatedInMixedGraph(t *testing.T) {
	nodes := []Node{{ID: "late-root"}, {ID: "a"}, {ID: "b", DependsOn: []string{"a"}}}
	p, err := Build(Request{
		Nodes:      nodes,
		NodeStatus: map[string]string{"late-root": "succeeded", "a": "succeeded", "b": "succeeded"},
		RunStatus:  "succeeded", Target: "b", Mode: ModeForce,
	})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Skip", p.Skip, []string{"late-root", "a"})
	eq(t, "Run", p.Run, []string{"b"})
	if len(p.Anomalies) != 0 {
		t.Fatalf("根 Isolated 后不应有失序异常: %+v", p.Anomalies)
	}
}

// 未知运行态：内核按阻塞侧处置，显式声明也不豁免（issue #219 口径）。
func TestUnknownStatusBlocksEvenWithDeclaration(t *testing.T) {
	p, err := Build(Request{
		Nodes: linear(), NodeStatus: map[string]string{"a": "succeeded"},
		RunStatus: "aborted", Target: "a", Mode: ModeForce,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Blocked {
		t.Fatal("未知状态应阻塞")
	}
	found := false
	for _, a := range p.Anomalies {
		if a.Kind == "unknown_status" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应报 unknown_status: %+v", p.Anomalies)
	}
}

// 非法输入：模式/目标必须显形（不静默返回空计划）。
func TestValidation(t *testing.T) {
	if _, err := Build(Request{Nodes: linear(), Target: "a", Mode: "noop"}); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("非法模式应报 ErrInvalidMode: %v", err)
	}
	if _, err := Build(Request{Nodes: linear(), Target: "zzz", Mode: ModeForce}); !errors.Is(err, ErrTargetNotInGraph) {
		t.Fatalf("图外目标应报 ErrTargetNotInGraph: %v", err)
	}
	if _, err := Build(Request{Nodes: linear(), Target: "  ", Mode: ModeForce}); !errors.Is(err, ErrTargetNotInGraph) {
		t.Fatalf("空目标应报 ErrTargetNotInGraph: %v", err)
	}
}

// 图 → 节点：入边即前驱；悬空/自环边忽略。
func TestNodesFromGraph(t *testing.T) {
	g := &agents.GraphDef{
		Nodes: []agents.GraphNode{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: ""}},
		Edges: []agents.GraphEdge{
			{From: "a", To: "b"}, {From: "b", To: "c"}, {From: "b", To: "b"},
			{From: "ghost", To: "c"},
		},
	}
	nodes := NodesFromGraph(g)
	if len(nodes) != 3 {
		t.Fatalf("空 ID 节点应剔除: %+v", nodes)
	}
	if len(nodes[0].DependsOn) != 0 {
		t.Fatalf("a 无前驱: %+v", nodes[0])
	}
	eq(t, "b.deps", nodes[1].DependsOn, []string{"a"})
	if len(nodes[2].DependsOn) != 1 || nodes[2].DependsOn[0] != "b" {
		t.Fatalf("c 只认图内入边 b（自环/悬空忽略）: %+v", nodes[2].DependsOn)
	}
}
