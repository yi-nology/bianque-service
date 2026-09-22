// 技能预算 conf 换算测试（批次五十三沉淀后改薄）：0=缺省 / 负=不限 / 正=显式值。
// 渲染降级与全文截断的机制语义由 agentkit skill 包测试钉住（v0.10.18）；
// 常量别名与装配链（WithSkillBudget→assemble/Run 消费）在此钉住。
package runner

import (
	"testing"

	"git.enjoye.top/enjoydream/agentkit/skill"
)

func TestSkillBudgetDefaults(t *testing.T) {
	r := &Runner{}
	if r.skillListBudgetOrDefault() != skill.DefaultListBudget {
		t.Fatalf("未配置应回落缺省清单预算: %d", r.skillListBudgetOrDefault())
	}
	if r.skillContentCapOrDefault() != skill.DefaultContentCap {
		t.Fatalf("未配置应回落缺省全文上限: %d", r.skillContentCapOrDefault())
	}
	// 常量别名与 agentkit 单源一致（漂移即编译/断言双拦）。
	if DefaultSkillListBudget != skill.DefaultListBudget || DefaultSkillContentCap != skill.DefaultContentCap {
		t.Fatal("bianque 缺省常量应与 agentkit 单源一致")
	}
}

func TestSkillBudgetOverrideAndUnlimited(t *testing.T) {
	r := NewRunner(nil, nil, nil).WithSkillBudget(500, -1)
	if got := r.skillListBudgetOrDefault(); got != 500 {
		t.Fatalf("显式正值应直传: %d", got)
	}
	if got := r.skillContentCapOrDefault(); got != 0 {
		t.Fatalf("负值应换算为 0（不限）: %d", got)
	}
	// 不限形态：负清单预算换算为 0（RenderList 0=不限）。
	r2 := NewRunner(nil, nil, nil).WithSkillBudget(-1, -1)
	if r2.skillListBudgetOrDefault() != 0 {
		t.Fatal("负清单预算应换算为 0（不限）")
	}
}
