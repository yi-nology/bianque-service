// Package skills 技能资产层的 bianque 侧引用（沉淀注记 2026-09-11）：
// 技能加载/元数据/校验/写回/版本区间已下沉 agentkit/skill（v0.9.2，
// 见 agentkit CHANGELOG）——本包只保留领域侧别名，历史调用点零改动。
// 平台语义仍在 bianque：pack 布局装配（agents.LoadExperts）、reload 校验矩阵、
// 挂摘覆盖与弃用窗口强制（service 层）。
package skills

import akskill "git.enjoye.top/enjoydream/agentkit/skill"

// Library 技能库（多根热替换；实现 agentkit skill.Provider/Lister/AliasResolver
// ——决策式 use_skill 直接传库实例，无需再包适配层）。
type Library = akskill.Library

// SkillMeta 技能元数据（frontmatter，名册/血缘面契约）。
type SkillMeta = akskill.LibMeta

// MCPDep 技能声明的 MCP 依赖（静态契约：血缘展示 + 清单对账；不拦截派发）。
type MCPDep = akskill.MCPDep

// Deprecated 弃用窗口（maturity=deprecated 时 remove_after 必填）。
type Deprecated = akskill.Deprecated

// 运行模式与成熟度阶梯（语义见 agentkit/skill）。
const (
	ModeStatic   = akskill.ModeStatic   // 静态注入：全文拼进系统提示
	ModeOnDemand = akskill.ModeOnDemand // 决策式：清单注入 + use_skill 按需取全文

	DefaultVersion = akskill.DefaultVersion // 0.0.0

	MaturityExperimental = akskill.MaturityExperimental
	MaturityStable       = akskill.MaturityStable
	MaturityFrozen       = akskill.MaturityFrozen
	MaturityDeprecated   = akskill.MaturityDeprecated
)

// 加载与写回（函数值别名；语义单一源在 agentkit/skill）。
var (
	LoadFromFS     = akskill.LoadFromFS
	VersionInRange = akskill.VersionInRange
	RewriteMode    = akskill.RewriteMode
	RewriteBody    = akskill.RewriteBody
)
