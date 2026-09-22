// 技能上下文预算（批次五十三沉淀后改薄）：清单降级与全文上限的机制单源在
// agentkit/skill（RenderList / AsSkillTool WithContentCap，见 agentkit CHANGELOG
// v0.10.18）；本文件只保留 conf 值 → 生效值的换算（0=缺省，负=不限）。
package runner

import (
	"git.enjoye.top/enjoydream/agentkit/skill"
)

// 缺省预算引用 agentkit 单源（bianque 历史常量收敛为别名）。
const (
	DefaultSkillListBudget = skill.DefaultListBudget // 清单注入预算（字节，缺省 20000）
	DefaultSkillContentCap = skill.DefaultContentCap // use_skill 全文上限（字节，缺省 100000）
)

// WithSkillBudget 注入清单预算与全文上限（conf skills.list_budget_bytes /
// skills.content_cap_bytes；0=回落缺省值，负=不限）。
func (r *Runner) WithSkillBudget(listBudget, contentCap int) *Runner {
	r.skillListBudget = listBudget
	r.skillContentCap = contentCap
	return r
}

// skillListBudgetOrDefault 清单预算生效值（未配置=缺省；负=不限——0 传 RenderList）。
func (r *Runner) skillListBudgetOrDefault() int {
	switch {
	case r.skillListBudget > 0:
		return r.skillListBudget
	case r.skillListBudget < 0:
		return 0 // 0 = 不限
	default:
		return DefaultSkillListBudget
	}
}

// skillContentCapOrDefault 全文上限生效值（未配置=缺省；负=不限——0 传 WithContentCap）。
func (r *Runner) skillContentCapOrDefault() int {
	switch {
	case r.skillContentCap > 0:
		return r.skillContentCap
	case r.skillContentCap < 0:
		return 0 // 0 = 不限
	default:
		return DefaultSkillContentCap
	}
}
