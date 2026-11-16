package agents

// 包链装载期自动迁移（spec 2026-10-22 §5.9）判据。
//
// 背景：包内容单源在上游仓（bianque-hub），本仓不能逐包改 chain.yaml；而 v2 树模型
// 的能力面（无变量池、无节点级错误策略、事件按层级 path 留痕）已被 v3 图模型取代。
// ⇒ v2 包链在**装载期自动迁移**成图：存量包零改动获得新能力，且不破内容单源纪律。
//
// 本文件盯四件事：
//  ① **派发边不丢**（最危险的失败形态：图模型下 ch.Steps 为空 ⇒ 按 Steps 取边 ⇒
//     链顶派发到叶子被 Guard 拒，症状是「链跑不出专家」，且不报错）；
//  ② 迁移**确定性**（同一份包两次装载得到同一张图）；
//  ③ 坏包链**错误文案**仍是包作者熟悉的那套（先按 v2 规则校验再迁移）；
//  ④ v3 原生包链（包作者直接写图）也能装载。

import (
	"strings"
	"testing"
	"testing/fstest"
)

// packChainFS 造一个带 chain.yaml 的包（chainYAML 为链声明原文）。
func packChainFS(chainYAML string) fstest.MapFS {
	fsys := packFS()
	fsys["k8s/chain.yaml"] = mf(chainYAML)
	return fsys
}

const v2ChainYAML = `slug: workflow/k8s-diagnosis
name: K8s链
route_priority: P1
route_group: container
route_keywords: [k8s诊断]
steps:
  - agent: specialists/pod
    instruction: "分析 {{input}}"
  - type: notify
    message: "完成"
`

// TestPackChainAutoMigratesToGraph v2 包链装载后成为图模型，且派发边完整。
func TestPackChainAutoMigratesToGraph(t *testing.T) {
	out, err := LoadExperts(packChainFS(v2ChainYAML), 8)
	if err != nil {
		t.Fatalf("v2 包链应装载成功（装载期自动迁移）: %v", err)
	}
	ch := out.Chains["workflow/k8s-diagnosis"]
	if ch == nil {
		t.Fatalf("包链未入视图: %+v", out.Chains)
	}
	if !ch.IsGraph() {
		t.Fatalf("v2 包链应被装载期迁成图模型")
	}
	if len(ch.Steps) != 0 {
		t.Fatalf("图模型下应单表示（不保留树），实际仍带 %d 步", len(ch.Steps))
	}
	// 节点数：图=顶点数（2 个节点：agent + notify）
	if n := ChainNodeCount(ch); n != 2 {
		t.Fatalf("节点数应为 2，实际 %d", n)
	}
	// ⭐ **派发边不能丢**：链顶必须能派发到叶子专家（Guard 校验用）。
	top, ok := out.Reg.Get("workflow/k8s-diagnosis")
	if !ok {
		t.Fatalf("链顶未注册")
	}
	found := false
	for _, a := range top.DispatchAllow {
		if a == "specialists/pod" {
			found = true
		}
	}
	if !found {
		t.Fatalf("链顶派发边丢了叶子专家（Guard 会拒派发）: %v", top.DispatchAllow)
	}
}

// TestPackChainMigrationDeterministic 迁移确定性：同一份包两次装载得到同一张图。
func TestPackChainMigrationDeterministic(t *testing.T) {
	out1, err := LoadExperts(packChainFS(v2ChainYAML), 8)
	if err != nil {
		t.Fatalf("装载失败: %v", err)
	}
	out2, err := LoadExperts(packChainFS(v2ChainYAML), 8)
	if err != nil {
		t.Fatalf("装载失败: %v", err)
	}
	g1, g2 := out1.Chains["workflow/k8s-diagnosis"].Graph, out2.Chains["workflow/k8s-diagnosis"].Graph
	if len(g1.Nodes) != len(g2.Nodes) || len(g1.Edges) != len(g2.Edges) {
		t.Fatalf("两次装载的图规模不一致: %d/%d vs %d/%d",
			len(g1.Nodes), len(g1.Edges), len(g2.Nodes), len(g2.Edges))
	}
	for i := range g1.Nodes {
		if g1.Nodes[i].ID != g2.Nodes[i].ID {
			t.Fatalf("节点 id 不稳定: %s vs %s", g1.Nodes[i].ID, g2.Nodes[i].ID)
		}
	}
	for i := range g1.Edges {
		if g1.Edges[i] != g2.Edges[i] {
			t.Fatalf("边不稳定: %+v vs %+v", g1.Edges[i], g2.Edges[i])
		}
	}
}

// TestPackChainBadV2KeepsFamiliarError 坏 v2 包链：错误文案仍是 v2 那套（步骤校验失败）。
func TestPackChainBadV2KeepsFamiliarError(t *testing.T) {
	bad := `slug: workflow/k8s-diagnosis
name: K8s链
route_priority: P1
route_group: container
route_keywords: [k8s诊断]
steps:
  - agent: specialists/pod
    instruction: ""
`
	_, err := LoadExperts(packChainFS(bad), 8)
	if err == nil {
		t.Fatalf("坏包链应 fail-fast")
	}
	if !strings.Contains(err.Error(), "步骤校验失败") {
		t.Fatalf("错误文案应是包作者熟悉的 v2 那套（步骤校验失败），实际: %v", err)
	}
}

// TestPackChainLeadingParallelAccepted 链首是 parallel ⇒ 迁成多入口图 ⇒ **装载成功**。
//
// ⚠️ 这条用例**改写过**：原断言是「链首并行（多入口）应拒绝装载」——那条规则挡住
// 了沉淀通道（同族：v2 的链首并行在图模型里是多根，而「入口必须唯一」把它拒了）。
// 批次四百三十一（用户拍板方案 B）后：多入口 = **并行起跑**，是 v2「链首并行」的
// 图模型表达 ⇒ 迁得动 ⇒ 包链也能装载（存量包零改动获得新能力）。
func TestPackChainLeadingParallelAccepted(t *testing.T) {
	parallelChain := `slug: workflow/k8s-diagnosis
name: K8s链
route_priority: P1
route_group: container
route_keywords: [k8s诊断]
steps:
  - type: parallel
    branches:
      - steps:
          - agent: specialists/pod
            instruction: x
      - steps:
          - agent: specialists/disk
            instruction: x
`
	out, err := LoadExperts(packChainFS(parallelChain), 8)
	if err != nil {
		t.Fatalf("链首并行（多入口 = 并行起跑）应装载成功: %v", err)
	}
	ch := out.Chains["workflow/k8s-diagnosis"]
	if ch == nil {
		t.Fatalf("包链未入视图: %+v", out.Chains)
	}
	if !ch.IsGraph() {
		t.Fatalf("应被装载期迁成图模型")
	}
	if n := ChainNodeCount(ch); n != 2 {
		t.Fatalf("节点数应为 2（两个分支首节点各自成入口），实际 %d", n)
	}
}

// TestPackChainNativeV3 v3 原生包链（包作者直接写图模型）也能装载。
func TestPackChainNativeV3(t *testing.T) {
	native := `slug: workflow/k8s-diagnosis
name: K8s链
version: 3
route_priority: P1
route_group: container
route_keywords: [k8s诊断]
nodes:
  - id: n1
    type: agent
    agent: specialists/pod
    instruction: "分析 {{sys.input}}"
  - id: n2
    type: notify
    message: "完成"
edges:
  - {from: n1, to: n2}
`
	out, err := LoadExperts(packChainFS(native), 8)
	if err != nil {
		t.Fatalf("v3 原生包链应装载成功: %v", err)
	}
	ch := out.Chains["workflow/k8s-diagnosis"]
	if ch == nil || !ch.IsGraph() {
		t.Fatalf("v3 原生包链应是图模型")
	}
	if n := ChainNodeCount(ch); n != 2 {
		t.Fatalf("节点数应为 2，实际 %d", n)
	}
	top, _ := out.Reg.Get("workflow/k8s-diagnosis")
	found := false
	for _, a := range top.DispatchAllow {
		if a == "specialists/pod" {
			found = true
		}
	}
	if !found {
		t.Fatalf("v3 原生包链派发边缺失: %v", top.DispatchAllow)
	}
}

// TestPackChainV3UnreachableRejected v3 包链的图级校验在装载期即拦（环/悬空边）。
func TestPackChainV3UnreachableRejected(t *testing.T) {
	bad := `slug: workflow/k8s-diagnosis
name: K8s链
version: 3
route_priority: P1
route_group: container
route_keywords: [k8s诊断]
nodes:
  - id: n1
    type: agent
    agent: specialists/pod
    instruction: x
  - id: n2
    type: agent
    agent: specialists/disk
    instruction: x
edges:
  - {from: n1, to: n2}
  - {from: n2, to: n1}
`
	_, err := LoadExperts(packChainFS(bad), 8)
	if err == nil {
		t.Fatalf("有环的 v3 包链应 fail-fast")
	}
	if !strings.Contains(err.Error(), "图校验失败") && !strings.Contains(err.Error(), "环") {
		t.Fatalf("错误应点名图校验/环，实际: %v", err)
	}
}
