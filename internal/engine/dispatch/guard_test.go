package dispatch

import (
	"errors"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

const testMaxDepth = 5

func testGuard(t *testing.T) *Guard {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), testMaxDepth)
	if err != nil {
		t.Fatalf("加载内嵌注册表失败: %v", err)
	}
	return NewGuard(out.Reg, testMaxDepth)
}

// 治理双断言（DONE_CHECKLIST 1.9）：矩阵配错 = 测试红 = 启动拓扑被破坏。
func TestGovernanceAssertions(t *testing.T) {
	g := testGuard(t)

	// 断言一：调度器不可直达执行（执行必经审批闸门）。
	err := g.Assert("ops-scheduler", "workflow/heal-execute", 0)
	var deny *DenyError
	if !errors.As(err, &deny) {
		t.Fatalf("scheduler→heal-execute 必须被拒绝, got: %v", err)
	}

	// 断言二：变更管控是全拓扑唯一可派发执行的节点。
	if err := g.Assert("compliance/change-control", "workflow/heal-execute", 1); err != nil {
		t.Fatalf("change-control→heal-execute 必须放行, got: %v", err)
	}
	for _, caller := range []string{"workflow/fault-diagnosis", "platform/ask-ops",
		"specialists/security-assistant", "workflow/heal-plan"} {
		if err := g.Assert(caller, "workflow/heal-execute", 1); !errors.As(err, &deny) {
			t.Fatalf("%s→heal-execute 应拒绝, got: %v", caller, err)
		}
	}
}

func TestSchedulerNormalRoutes(t *testing.T) {
	g := testGuard(t)
	for _, callee := range []string{"workflow/fault-diagnosis", "workflow/heal-plan",
		"platform/ask-ops", "specialists/security-assistant"} {
		if err := g.Assert("ops-scheduler", callee, 0); err != nil {
			t.Fatalf("scheduler→%s 应放行: %v", callee, err)
		}
	}
}

func TestLeafNodesFullySealed(t *testing.T) {
	g := testGuard(t)
	for _, leaf := range []string{"specialists/memory-analysis", "specialists/io-analysis",
		"specialists/network-analysis", "platform/ask-ops", "workflow/heal-execute"} {
		for _, callee := range []string{"ops-scheduler", "workflow/fault-diagnosis", leaf} {
			if err := g.Assert(leaf, callee, 3); err == nil {
				t.Fatalf("叶节点 %s→%s 应拒绝（不横向互调）", leaf, callee)
			}
		}
	}
}

func TestDepthExceeded(t *testing.T) {
	g := testGuard(t)
	err := g.Assert("ops-scheduler", "workflow/fault-diagnosis", testMaxDepth)
	var deny *DenyError
	if !errors.As(err, &deny) || deny.Reason != "depth_exceeded" {
		t.Fatalf("超深派发应拒绝, got: %v", err)
	}
	if err := g.AssertDepth(testMaxDepth); err == nil {
		t.Fatal("AssertDepth 超限应报错")
	}
}

func TestSelfDispatchDenied(t *testing.T) {
	g := testGuard(t)
	err := g.Assert("workflow/fault-diagnosis", "workflow/fault-diagnosis", 1)
	var deny *DenyError
	if !errors.As(err, &deny) || deny.Reason != "self_dispatch" {
		t.Fatalf("自派发应拒绝, got: %v", err)
	}
}

// 悬空 allow 引用 → 注册表构建失败（check_consistency D 节等价，启动即失败）。
func TestDanglingAllowRejected(t *testing.T) {
	defs := []*agents.AgentDef{
		{Slug: "ops-scheduler", Name: "调度", Layer: "primary", Kind: agents.KindEngine,
			DispatchAllow: []string{"workflow/ghost"}},
	}
	if _, err := agents.NewRegistry(defs, testMaxDepth); err == nil {
		t.Fatal("悬空引用应导致构建失败")
	}
}

// 静态最深链超限 → 构建失败。
func TestStaticDepthRejected(t *testing.T) {
	defs := []*agents.AgentDef{
		{Slug: "a", Name: "A", Layer: "flow", Kind: agents.KindEngine, DispatchAllow: []string{"b"}},
		{Slug: "b", Name: "B", Layer: "flow", Kind: agents.KindEngine, DispatchAllow: []string{"c"}},
		{Slug: "c", Name: "C", Layer: "expert", Kind: agents.KindEngine},
	}
	if _, err := agents.NewRegistry(defs, 2); err == nil {
		t.Fatal("静态链 3 > MaxDepth 2 应构建失败")
	}
	if _, err := agents.NewRegistry(defs, 3); err != nil {
		t.Fatalf("MaxDepth=3 应通过: %v", err)
	}
}

// 内嵌注册表静态深度合规（真实拓扑 ≤5）。
func TestEmbeddedRegistryLoads(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), testMaxDepth)
	if err != nil {
		t.Fatalf("内嵌注册表加载失败: %v", err)
	}
	reg := out.Reg
	if len(reg.Slugs()) < 11 {
		t.Fatalf("期望 ≥11 个 agent 定义, got %d", len(reg.Slugs()))
	}
	// llm prompt 资产可读。
	if _, err := reg.Prompt("workflow/heal-plan"); err != nil {
		t.Fatalf("heal-plan prompt 应可读: %v", err)
	}
}
