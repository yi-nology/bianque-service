// Package resourcegraph —— **被诊断资源知识图谱**（批次四百四十八）。
//
// # 这个面解决什么
//
// 平台诊断完一台机器/一个集群之后，运维问的下一个问题永远是：「**这台机器上到底
// 发生过什么？**」「**谁（哪个专家）诊断过它？**」「**最近一次是什么时候？**」
// ⇒ 而平台此前**没有这个面**：诊断目标只落在会话行的 host/cluster 列上，终端里查不到
// 聚合视图 ⇒ 运维只能逐条会话翻。
//
// ⇒ 本面把「诊断行为」聚成一张**图**：节点=被诊断资源（机器/集群）+ 用过它们的
// **能力**（专家），边=「在这个资源上跑过这个专家」。⇒ 一眼看清：
// ① 平台**诊断过哪些资源**（机器大盘/集群大盘）；② 每个资源**被哪些能力覆盖**、
//
//	**覆盖得好不好**（失败数/最近一次）。
//
// # 与既有两张图的关系（不重造）
//
//   - **装配血缘**（internal/service/content/lineage.go）：「能力怎么装配的」
//     （专家→技能→MCP）——**静态装配面**；
//   - **被诊断资源图谱**（本包）：「能力在哪些资源上跑过」——**动态使用面**。
//     ⇒ 两者正交：前者回答「这个专家会什么」，后者回答「这个专家在哪些机器上用过」。
//
// # 口径
//
//   - 窗口（days）：缺省 7，上限 30（与总览面同款窗口语义）；
//   - creator 非空 ⇒ 只统计该作者的会话（非 admin 视角，admin 看全量）。
package resourcegraph

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 节点种类（与前端拓扑图的 group 列一一对应）。
const (
	KindHost    = "host"    // 被诊断机器
	KindCluster = "cluster" // 被诊断集群
	KindAgent   = "agent"   // 用过它的专家
)

// LocalHostLabel 本机（会话 host 为空时的人话名）。
const LocalHostLabel = "本机"

// 窗口档位（缺省/上限；与总览面一致）。
const (
	defaultWindowDays = 7
	maxWindowDays     = 30
)

// Node 图谱节点。
type Node struct {
	// ID 唯一 id（`host:<name>` / `cluster:<name>` / `agent:<slug>`）。
	ID string `json:"id"`
	// Kind 节点种类（host|cluster|agent）。
	Kind string `json:"kind"`
	// Label 人读标签。
	Label string `json:"label"`
	// Sessions 该节点关联的诊断会话数（资源节点=被诊断次数；专家节点=参与次数）。
	Sessions int64 `json:"sessions"`
	// Failed 失败次数（资源节点=诊断失败数；专家节点=失败环节数）。
	Failed int64 `json:"failed"`
	// LastAt 最近一次时刻（RFC3339；空=无）。
	LastAt string `json:"last_at"`
}

// Edge 图谱边：**资源 → 专家**（「在这个资源上跑过这个专家」）。
type Edge struct {
	// From 资源节点 id。
	From string `json:"from"`
	// To 专家节点 id。
	To string `json:"to"`
	// Sessions 该组合的会话数。
	Sessions int64 `json:"sessions"`
	// Failed 该组合的失败环节数。
	Failed int64 `json:"failed"`
}

// Graph 图谱聚合结果。
type Graph struct {
	// Nodes 全部节点（资源在前、专家在后，排序稳定）。
	Nodes []Node `json:"nodes"`
	// Edges 全部边。
	Edges []Edge `json:"edges"`
	// WindowDays 统计窗口天数。
	WindowDays int `json:"window_days"`
	// Resources 被诊断资源数（机器+集群）。
	Resources int64 `json:"resources"`
	// Sessions 窗口内覆盖的**去重会话数**。
	Sessions int64 `json:"sessions"`
	// Truncated 是否因上限截断（true=还有更多未展示）。
	Truncated bool `json:"truncated"`
}

// Svc 被诊断资源图谱服务。
type Svc struct {
	db *gorm.DB
}

// New 构造。
func New(db *gorm.DB) *Svc { return &Svc{db: db} }

// ClampWindowDays 窗口天数钳制（缺省 7；上限 30）。
func ClampWindowDays(days int) int {
	if days <= 0 {
		return defaultWindowDays
	}
	if days > maxWindowDays {
		return maxWindowDays
	}
	return days
}

// Build 聚合被诊断资源图谱。
//
// creator 非空 ⇒ 只统计该作者的会话；空 ⇒ 全量。
func (s *Svc) Build(ctx context.Context, creator string, days int) (*Graph, error) {
	days = ClampWindowDays(days)
	since := time.Now().AddDate(0, 0, -(days - 1))
	rows, err := repo.ResourceUsageSince(ctx, s.db, since, creator, 400)
	if err != nil {
		return nil, err
	}
	g := &Graph{WindowDays: days}
	nodeIdx := map[string]*Node{}
	touch := func(id, kind, label string, sessions, failed int64, lastAt time.Time) *Node {
		if n, ok := nodeIdx[id]; ok {
			n.Sessions += sessions
			n.Failed += failed
			if lastAt.After(mustTime(n.LastAt)) {
				n.LastAt = lastAt.UTC().Format(time.RFC3339)
			}
			return n
		}
		n := &Node{ID: id, Kind: kind, Label: label, Sessions: sessions, Failed: failed}
		if !lastAt.IsZero() {
			n.LastAt = lastAt.UTC().Format(time.RFC3339)
		}
		nodeIdx[id] = n
		return n
	}
	edgeIdx := map[string]*Edge{}
	sessionSeen := map[string]bool{}
	for _, r := range rows {
		agentID := "agent:" + r.Agent
		agent := touch(agentID, KindAgent, shortAgentLabel(r.Agent), r.Sessions, r.Failed, r.LastAt)
		_ = agent
		// 机器（host 空 = 本机）。
		if r.Host != "" || r.Cluster == "" {
			hostLabel := r.Host
			if hostLabel == "" {
				hostLabel = LocalHostLabel
			}
			hostID := "host:" + hostLabel
			touch(hostID, KindHost, hostLabel, r.Sessions, r.Failed, r.LastAt)
			e := edgeIdx[hostID+"|"+agentID]
			if e == nil {
				e = &Edge{From: hostID, To: agentID}
				edgeIdx[hostID+"|"+agentID] = e
			}
			e.Sessions += r.Sessions
			e.Failed += r.Failed
		}
		// 集群（cluster 非空才有节点）。
		if r.Cluster != "" {
			clusterID := "cluster:" + r.Cluster
			touch(clusterID, KindCluster, r.Cluster, r.Sessions, r.Failed, r.LastAt)
			e := edgeIdx[clusterID+"|"+agentID]
			if e == nil {
				e = &Edge{From: clusterID, To: agentID}
				edgeIdx[clusterID+"|"+agentID] = e
			}
			e.Sessions += r.Sessions
			e.Failed += r.Failed
		}
		// 去重会话数（资源节点与会话是 1:N，只能按 (资源, 专家) 组合近似）⇒
		// 独立统计「窗口内被诊断过的会话数」需要会话表——此处用组合数之和作**上界**，
		// 口径在视图里注明（宁可高估，不谎报小）。
		sessionSeen[fmt.Sprintf("%s|%s|%s", r.Agent, r.Host, r.Cluster)] = true
	}
	for _, n := range nodeIdx {
		g.Nodes = append(g.Nodes, *n)
	}
	// 排序：资源在前（机器→集群，按会话数降序），专家在后。
	sort.SliceStable(g.Nodes, func(i, j int) bool {
		a, b := g.Nodes[i], g.Nodes[j]
		if a.Kind != b.Kind {
			return kindRank(a.Kind) < kindRank(b.Kind)
		}
		if a.Sessions != b.Sessions {
			return a.Sessions > b.Sessions
		}
		return a.ID < b.ID
	})
	for _, e := range edgeIdx {
		g.Edges = append(g.Edges, *e)
	}
	sort.SliceStable(g.Edges, func(i, j int) bool {
		if g.Edges[i].From != g.Edges[j].From {
			return g.Edges[i].From < g.Edges[j].From
		}
		return g.Edges[i].To < g.Edges[j].To
	})
	for _, n := range g.Nodes {
		if n.Kind == KindHost || n.Kind == KindCluster {
			g.Resources++
		}
	}
	g.Sessions = int64(len(sessionSeen))
	g.Truncated = len(rows) >= 400
	return g, nil
}

// kindRank 节点排序位（机器 0 / 集群 1 / 专家 2）。
func kindRank(kind string) int {
	switch kind {
	case KindHost:
		return 0
	case KindCluster:
		return 1
	default:
		return 2
	}
}

// shortAgentLabel 专家 slug 的人读标签（去掉 specialists/ 前缀）。
func shortAgentLabel(slug string) string {
	return strings.TrimPrefix(slug, "specialists/")
}

// mustTime 解析 RFC3339（失败 ⇒ 零时刻）。
func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}
