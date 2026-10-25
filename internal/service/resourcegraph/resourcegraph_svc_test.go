// 被诊断资源知识图谱判据（批次四百四十八）。
//
// 钉住的是**聚合语义**（资源节点/专家节点/边/计数/窗口/口径）——这四条错了，图谱
// 就是一张骗人的图：
//  1. 资源节点=**被诊断过的目标**（机器 host + 集群 cluster），不是「平台知道的主机」
//     （平台**没有**主机清单——资源只能从诊断行为里长出来）；
//  2. 边=**资源 → 专家**（这个专家在这个资源上跑过）；
//  3. 计数（会话数/失败数）按聚合行求和；
//  4. 口径：admin 全量 / 非 admin 只看本人（creator 过滤）+ 窗口钳制。
package resourcegraph

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// seedGraph 造三台被诊断资源 + 若干环节。
//
//	s1: host=web-01, creator=alice, 专家 io-analysis（成功）+ k8s-health（失败）
//	s2: host=web-01, creator=alice, 专家 io-analysis（成功）⇒ 同资源同专家跨会话聚合
//	s3: host=db-01,  creator=bob,   专家 io-analysis（成功）
//	s4: host="" 且无 cluster ⇒ 本机, creator=alice, 专家 io-analysis（成功）
//	s5: host="" 且 cluster=k8s-a ⇒ 集群目标（**不另生「本机」节点**——目标就是集群）
func seedGraph(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now()
	sessions := []model.Session{
		{SessionID: "s1", Creator: "alice", Host: "web-01", Status: model.SessionSucceeded, CreatedAt: now},
		{SessionID: "s2", Creator: "alice", Host: "web-01", Status: model.SessionSucceeded, CreatedAt: now},
		{SessionID: "s3", Creator: "bob", Host: "db-01", Status: model.SessionSucceeded, CreatedAt: now},
		{SessionID: "s4", Creator: "alice", Host: "", Status: model.SessionSucceeded, CreatedAt: now},
		{SessionID: "s5", Creator: "alice", Host: "", Cluster: "k8s-a", Status: model.SessionSucceeded, CreatedAt: now},
	}
	for i := range sessions {
		if err := db.Create(&sessions[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	steps := []model.CaseStep{
		{SessionID: "s1", AgentSlug: "specialists/io-analysis", Status: "succeeded", CreatedAt: now},
		{SessionID: "s1", AgentSlug: "specialists/k8s-health", Status: "failed", CreatedAt: now},
		{SessionID: "s2", AgentSlug: "specialists/io-analysis", Status: "succeeded", CreatedAt: now},
		{SessionID: "s3", AgentSlug: "specialists/io-analysis", Status: "succeeded", CreatedAt: now},
		{SessionID: "s4", AgentSlug: "specialists/io-analysis", Status: "succeeded", CreatedAt: now},
		{SessionID: "s5", AgentSlug: "specialists/k8s-health", Status: "succeeded", CreatedAt: now},
	}
	for i := range steps {
		if err := db.Create(&steps[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// nodeByID 取节点。
func nodeByID(g *Graph, id string) *Node {
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			return &g.Nodes[i]
		}
	}
	return nil
}

// edgeBetween 取边。
func edgeBetween(g *Graph, from, to string) *Edge {
	for i := range g.Edges {
		if g.Edges[i].From == from && g.Edges[i].To == to {
			return &g.Edges[i]
		}
	}
	return nil
}

func TestResourceGraphNodesAndEdges(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	seedGraph(t, db)
	svc := New(db)

	g, err := svc.Build(context.Background(), "", 7)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	// 资源节点：两台机器（web-01 / db-01）+ 本机 + 一个集群。
	if nodeByID(g, "host:web-01") == nil {
		t.Fatalf("应含机器节点 web-01: %+v", g.Nodes)
	}
	if nodeByID(g, "host:db-01") == nil {
		t.Fatalf("应含机器节点 db-01: %+v", g.Nodes)
	}
	if nodeByID(g, "host:本机") == nil {
		t.Fatalf("host 为空的会话应落「本机」节点: %+v", g.Nodes)
	}
	if nodeByID(g, "cluster:k8s-a") == nil {
		t.Fatalf("应含集群节点 k8s-a: %+v", g.Nodes)
	}
	// 专家节点：**id 用全 slug**（唯一），label 是去前缀的短名。
	agentNode := nodeByID(g, "agent:specialists/io-analysis")
	if agentNode == nil {
		t.Fatalf("应含专家节点 io-analysis: %+v", g.Nodes)
	}
	if agentNode.Label != "io-analysis" {
		t.Fatalf("专家节点 label 应去 specialists/ 前缀，实得 %q", agentNode.Label)
	}
	// 边：资源 → 专家。
	e := edgeBetween(g, "host:web-01", "agent:specialists/io-analysis")
	if e == nil {
		t.Fatalf("应含边 web-01 → io-analysis: %+v", g.Edges)
	}
	if e.Sessions != 2 {
		t.Fatalf("web-01 上 io-analysis 应聚合 2 个会话，实得 %d", e.Sessions)
	}
	// 失败计数：web-01 上 k8s-health 失败 1 次。
	e2 := edgeBetween(g, "host:web-01", "agent:specialists/k8s-health")
	if e2 == nil || e2.Failed != 1 {
		t.Fatalf("web-01 上 k8s-health 应记 1 次失败: %+v", e2)
	}
	// 集群边：k8s-a → k8s-health。
	if edgeBetween(g, "cluster:k8s-a", "agent:specialists/k8s-health") == nil {
		t.Fatalf("应含集群边 k8s-a → k8s-health: %+v", g.Edges)
	}
	// 资源数（机器+集群，不含专家节点）。
	if g.Resources != 4 {
		t.Fatalf("被诊断资源数应为 4（web-01/db-01/本机/k8s-a），实得 %d", g.Resources)
	}
}

func TestResourceGraphCreatorScope(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	seedGraph(t, db)
	svc := New(db)

	// 非 admin 视角（creator 过滤）⇒ 只看 alice 的会话 ⇒ db-01（bob 的）不可见。
	g, err := svc.Build(context.Background(), "alice", 7)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if nodeByID(g, "host:db-01") != nil {
		t.Fatalf("creator 过滤后不应出现他人的资源 db-01: %+v", g.Nodes)
	}
	if nodeByID(g, "host:web-01") == nil {
		t.Fatalf("creator 过滤后应仍见自己的资源 web-01: %+v", g.Nodes)
	}
	// admin 视角（creator 空）⇒ 全量。
	gAll, err := svc.Build(context.Background(), "", 7)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if nodeByID(gAll, "host:db-01") == nil {
		t.Fatalf("admin 视角应见全量资源: %+v", gAll.Nodes)
	}
}

func TestResourceGraphWindowClamp(t *testing.T) {
	if got := ClampWindowDays(0); got != defaultWindowDays {
		t.Fatalf("缺省窗口应为 %d，实得 %d", defaultWindowDays, got)
	}
	if got := ClampWindowDays(-3); got != defaultWindowDays {
		t.Fatalf("负窗口应回落缺省，实得 %d", got)
	}
	if got := ClampWindowDays(999); got != maxWindowDays {
		t.Fatalf("超限窗口应钳到 %d，实得 %d", maxWindowDays, got)
	}
}

// TestResourceGraphWindowExcludesOld 窗口外的诊断不进图谱（不是「全量历史」）。
func TestResourceGraphWindowExcludesOld(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().AddDate(0, 0, -60)
	now := time.Now()
	sessions := []model.Session{
		{SessionID: "old", Creator: "alice", Host: "old-host", Status: model.SessionSucceeded, CreatedAt: old},
		{SessionID: "new", Creator: "alice", Host: "new-host", Status: model.SessionSucceeded, CreatedAt: now},
	}
	for i := range sessions {
		if err := db.Create(&sessions[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	steps := []model.CaseStep{
		{SessionID: "old", AgentSlug: "specialists/io-analysis", Status: "succeeded", CreatedAt: old},
		{SessionID: "new", AgentSlug: "specialists/io-analysis", Status: "succeeded", CreatedAt: now},
	}
	for i := range steps {
		if err := db.Create(&steps[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	g, err := New(db).Build(context.Background(), "", 7)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if nodeByID(g, "host:old-host") != nil {
		t.Fatalf("窗口外的资源不应进图谱: %+v", g.Nodes)
	}
	if nodeByID(g, "host:new-host") == nil {
		t.Fatalf("窗口内的资源应进图谱: %+v", g.Nodes)
	}
}
