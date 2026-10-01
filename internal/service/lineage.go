// 装配血缘（完整版规划 Phase C，spec 2026-09-10-expert-skill-mcp-full-plan）：
// Lineage 是 used_by/granted_by 等反查字段的单一事实源——三 list API（experts/skills/mcp）
// 的反查字段改由这里供给，消灭双份计算漂移。随 reload/Resync 重建（Resync 改变挂摘，
// used_by 边随之变）；impact diff 基线为进程内 prev（重启首帧无 diff；双副本各自 diff 属预期）。
//
// 沉淀注记（2026-09-11）：图的机制（组装/diff/焦点遍历/并发读中枢）已下沉
// agentkit/lineage（v0.9.2，中性输入）；本文件只剩 bianque 侧适配——把
// agents.Snapshot（Registry + 技能库 + 挂摘覆盖）翻译成 lineage.Build 输入。
package service

import (
	"git.enjoye.top/enjoydream/agentkit/lineage"
	"git.enjoye.top/enjoydream/agentkit/pack"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// 图类型与影响面/焦点结构单一源在 agentkit/lineage；别名保持既有调用点与
// API JSON 形状不变。
type (
	// ExpertEdges 专家的装配边（slug → 技能/工具授予）。
	ExpertEdges = lineage.ExpertEdges
	// SkillEdges 技能的血缘边（name → 被谁引用 / 依赖哪些 MCP）。
	SkillEdges = lineage.SkillEdges
	// MCPEdges MCP server 的血缘边（server → 谁授予 / 谁声明依赖 / 契约清单）。
	MCPEdges = lineage.MCPEdges
	// Lineage 全量装配图（可序列化进 API 响应）。
	Lineage = lineage.Lineage
	// Impact reload 前后的结构化影响项（进 reload 响应；warnings 仍保留人读摘要）。
	Impact = lineage.Impact
	// LineageNode / LineageEdge / LineageFocus 焦点查询结果（邻接子图）。
	LineageNode  = lineage.LineageNode
	LineageEdge  = lineage.LineageEdge
	LineageFocus = lineage.LineageFocus
)

// DiffLineage 对比前后两份装配图，产出结构化影响清单（nil 基线=重启首帧无 diff）。
var DiffLineage = lineage.Diff

// BuildLineage 从快照+清单组装装配图（agentkit/lineage.Build 的 bianque 适配）。
// manifest 可为 nil（测试/降级路径）；used_by 以有效技能集为准（挂摘覆盖感知，
// 与既有 inventory 语义一致）。
func BuildLineage(snap *agents.Snapshot, manifests map[string]*pack.ToolManifest) *Lineage {
	if snap == nil || snap.Reg == nil {
		return lineage.Build(nil, nil, manifests)
	}
	experts := make([]lineage.Expert, 0, len(snap.Reg.Slugs()))
	for _, slug := range snap.Reg.Slugs() {
		def, _ := snap.Reg.Get(slug)
		e := lineage.Expert{Slug: slug, Skills: def.Skills}
		if snap.SkillsOverride != nil {
			if list, ok := snap.SkillsOverride[slug]; ok {
				e.Skills, e.Overridden = list, true // 页面挂摘覆盖（版本约束未校验）
			}
		}
		for _, g := range def.Tools {
			e.Grants = append(e.Grants, lineage.Grant{Server: g.Server, Allow: g.Allow})
		}
		experts = append(experts, e)
	}
	var skillInputs []lineage.Skill
	if snap.Skills != nil {
		skillInputs = make([]lineage.Skill, 0, len(snap.Skills.Names()))
		for _, n := range snap.Skills.Names() {
			meta := snap.Skills.Describe(n)
			skillInputs = append(skillInputs, lineage.Skill{
				Name: n, Version: meta.Version, Maturity: meta.Maturity,
				Source: meta.Source, RequiresMCP: meta.RequiresMCP,
				Provides: meta.Provides, Deprecated: meta.Deprecated,
			})
		}
	}
	return lineage.Build(experts, skillInputs, manifests)
}

// LineageHub 血缘中枢：reload/Resync 时重建，list API 与 lineage 端点共享读。
// 机制（锁/并发读）在 agentkit/lineage.Hub；此处补 Snapshot→图的适配。
// 零值可用；nil *LineageHub 的全部方法安全 no-op（测试/未接线路径）。
type LineageHub struct {
	h *lineage.Hub
}

// NewLineageHub 构造。
func NewLineageHub() *LineageHub { return &LineageHub{h: lineage.NewHub()} }

// Update reload 后重建血缘并保留新清单（返回新图供 impact diff 前挂载）。
// agentkit v0.11：Hub.Set 去返回值（返回的一直是调用方传入的图，零信息量）。
func (h *LineageHub) Update(snap *agents.Snapshot, manifests map[string]*pack.ToolManifest) *Lineage {
	lin := BuildLineage(snap, manifests)
	if h == nil {
		return lin
	}
	h.h.Set(lin, manifests)
	return lin
}

// Resync 以既有清单重建血缘（挂摘/禁用变化后 used_by 边随之刷新）。
func (h *LineageHub) Resync(snap *agents.Snapshot) {
	if h == nil {
		return
	}
	manifests := h.h.Manifests()
	h.h.Set(BuildLineage(snap, manifests), manifests)
}

// Get 当前血缘（未重建时 nil，调用方回退现场构建）。
func (h *LineageHub) Get() *Lineage {
	if h == nil {
		return nil
	}
	return h.h.Get()
}

// Manifests 最近一次 reload 的契约清单（未 reload 过为 nil）。
func (h *LineageHub) Manifests() map[string]*pack.ToolManifest {
	if h == nil {
		return nil
	}
	return h.h.Manifests()
}
