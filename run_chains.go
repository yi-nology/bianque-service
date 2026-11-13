// run_chains.go — 自定义诊断链相关装配闭包（自 run.go 拆出）：链反向血缘聚合与钉技能
// 校验缝两件，供专家服务（ExpertSvc）接线。
package main

import (
	"context"
	"slices"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/service/chain"
	skill "github.com/oagentkit/skillkit/skill"
)

// chainRefsFunc 专家名册链反向血缘闭包（spec 2026-09-30-chain-skill-pin §4.2）：包链
// （快照）+ 启用自定义链（模板表）两源聚合 expert slug → 引用链清单；停用链自动出列。
func chainRefsFunc(rootCtx context.Context, chainsSvc *chain.ChainSvc) func() map[string][]string {
	return func() map[string][]string {
		out := map[string][]string{}
		// 统一遍历面（v2 树 / v3 图）：图模型下 ch.Steps 为空（单表示），
		// 按 Steps 取会**静默丢链** ⇒ 专家页「被哪些链引用」少列。
		for slug, ch := range snapStore.Load().Chains {
			agents.WalkChainNodes(ch, func(v agents.ChainNodeView) {
				if v.Type == "agent" && v.Agent != "" {
					out[v.Agent] = append(out[v.Agent], slug)
				}
			})
		}
		for slug, ch := range chainsSvc.EnabledChainDefs(rootCtx) {
			agents.WalkChainNodes(ch, func(v agents.ChainNodeView) {
				if v.Type == "agent" && v.Agent != "" {
					out[v.Agent] = append(out[v.Agent], slug)
				}
			})
		}
		for k := range out {
			slices.Sort(out[k])
		}
		return out
	}
}

// skillCheckFunc 钉技能校验缝（spec 2026-09-30-chain-skill-pin）：快照技能库做存在性/
// 版本（阻断），专家有效技能集（文件基座 ⊕ 页面挂摘覆盖）做未挂提示（⚠ 建议）。
func skillCheckFunc() func(agentSlug string, ref skill.Decl) string {
	return func(agentSlug string, ref skill.Decl) string {
		snap := snapStore.Load()
		if snap == nil || snap.Skills == nil {
			return ""
		}
		var attached []string
		if def, ok := snap.Reg.Get(agentSlug); ok {
			attached = def.Skills
			if attached == nil {
				attached = []string{} // 在册零技能=空集检查（nil 哨兵=不在册跳过）
			}
			if list, o := snap.SkillsOverride[agentSlug]; o {
				attached = list
			}
		}
		return agents.ChainSkillProblem(snap.Skills, attached, ref)
	}
}
