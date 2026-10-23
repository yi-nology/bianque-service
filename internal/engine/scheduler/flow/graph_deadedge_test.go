package flow

import (
	"fmt"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// ─────────────────────────────────────────────────────────────────────────────
// 死边族执行面判据（批次四百二十）
//
// # 背景
//
// `on_error=fail-branch` 的 DSL 承诺（internal/agents/graph_v3.go）：
// 「失败走 port=fail 的出边；**无该边退化为 terminate**」。
//
// 此前该退化语义是**死分支**：`graphErrPolicy` 对 fail-branch **恒返回**
// `[]string{GraphPortFail}` ⇒ 执行面的「无 fail 端口 ⇒ 退化为 terminate」判断
// **永不成立** ⇒ 用户写了 fail-branch 却忘连 fail 边时：节点失败 → 激活 fail
// 端口 → 普通 out 边全部「已解析但未激活」→ 下游按 AND 汇聚被跳过 ⇒
// **链静默截断**（没有 error、没有 abort、终报显示「跑完了」）。
//
// 校验期已加规则拦（见 internal/agents/graph_v3_deadedge_test.go）；执行面这一层
// 防的是**绕过校验的图**（DB 直改 / 遗留行 / 其他写路径）⇒ 两层都有牙齿。
//
// ⭐ 判据要点名「终止」——只断言「没跑下游」的话，「静默截断」与「显式终止」
// 两种形态都满足 ⇒ 分不出修没修对。

// TestGraphExecFailBranchWithoutFailEdgeTerminates：fail-branch 但没有 fail 出边
// ⇒ **显式终止整图**（不是静默截断）。
func TestGraphExecFailBranchWithoutFailEdgeTerminates(t *testing.T) {
	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			graphNode("n1", agents.GraphNodeAgent),
			graphNode("n2", agents.GraphNodeNotify),
		},
		Edges: []agents.GraphEdge{{From: "n1", To: "n2"}},
	}
	f := newGraphFixture(t, g)
	f.behavior["n1"] = graphFakeBehavior{fail: true}
	g.Nodes[0].OnError = agents.ErrPolicyFailBranch
	st, err := f.run(t, g)
	if err != nil {
		t.Fatalf("图执行失败: %v", err)
	}
	// ⭐ 必须**显式终止**：st.Aborted 非空且点名「无 fail 分支」。
	if st.Aborted == "" {
		t.Fatalf("fail-branch 无 fail 出边 ⇒ 应显式终止整图（静默截断是最坏的形态），实际 Aborted=%q", st.Aborted)
	}
	if !strings.Contains(st.Aborted, "fail") {
		t.Fatalf("终止原因应点名 fail 分支，实际: %q", st.Aborted)
	}
	// 下游不应执行（终止 ⇒ 余下节点 skip）。
	for _, id := range f.executedNodes() {
		if id == "n2" {
			t.Fatalf("终止后下游不应执行，实际执行: %v", f.executedNodes())
		}
	}
}

// TestGraphErrPolicyFailBranchWithoutEdgeDegradesToTerminate：裁决函数层直测
// ——「无 fail 出边 ⇒ 退化为 terminate」。
//
// ⭐ 这条是**变异落点**：把 `if !hasFailEdge { return graphErrTerminate, ... }`
// 去掉 ⇒ 本用例变红（此前恒返回 graphErrFailBranch）。
func TestGraphErrPolicyFailBranchWithoutEdgeDegradesToTerminate(t *testing.T) {
	n := &agents.GraphNode{ID: "n1", Type: agents.GraphNodeAgent, OnError: agents.ErrPolicyFailBranch}
	// 无 fail 出边 ⇒ 退化为 terminate。
	action, ports, reason := graphErrPolicy(n, fmt.Errorf("boom"), false)
	if action != graphErrTerminate {
		t.Fatalf("无 fail 出边时应退化为 terminate，实际动作 %v", action)
	}
	if len(ports) != 0 {
		t.Fatalf("退化为 terminate 时不应有激活端口，实际 %v", ports)
	}
	if !strings.Contains(reason, "fail") {
		t.Fatalf("终止原因应点名 fail 分支，实际: %q", reason)
	}
	// 有 fail 出边 ⇒ 走 fail 端口（不退化）。
	action, ports, _ = graphErrPolicy(n, fmt.Errorf("boom"), true)
	if action != graphErrFailBranch {
		t.Fatalf("有 fail 出边时应走 fail 端口，实际动作 %v", action)
	}
	if len(ports) != 1 || ports[0] != agents.GraphPortFail {
		t.Fatalf("应激活 fail 端口，实际 %v", ports)
	}
}
