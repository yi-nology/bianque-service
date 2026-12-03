package runner

// 钉扎技能 assemble 注入语义（spec 2026-09-30-chain-skill-pin §3.1）：on_demand 技能
// 钉扎=全文强制注入（skills_pinned 段）且移出 use_skill 名单；static 已注入=引用式
// 强调不重复全文；未挂专家的技能也能钉（无视挂摘）；库缺失=跳过回落自由委派。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// pinnedSeedRunner seed 注册表 + seed 技能库的 Runner（on_demand 夹具：
// specialists/security-assistant 挂 security-ssh-attack，mode: on_demand）。
func pinnedSeedRunner(t *testing.T) *Runner {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	lib, err := skills.LoadFromFS(agents.SeedFS())
	if err != nil {
		t.Fatal(err)
	}
	return NewRunner(reg, nil, nil).WithSkills(lib)
}

func TestAssemblePinnedOnDemand(t *testing.T) {
	r := pinnedSeedRunner(t)
	def, ok := r.reg.Get("specialists/security-assistant")
	if !ok {
		t.Fatal("security-assistant 未注册")
	}
	// 基线：不钉时该技能在 on_demand 名单（清单注入，全文不在系统提示）
	_, _, onDemand, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if !containsStr(onDemand, "security-ssh-attack") {
		t.Fatalf("夹具技能应为 on_demand: %v", onDemand)
	}
	// 钉扎：全文进 skills_pinned 段 + 移出 on_demand 名单
	system, _, onDemand2, segs := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1", PinnedSkills: []string{"security-ssh-attack"}})
	if !strings.Contains(system, pinnedSkillHeader) {
		t.Fatal("系统提示缺钉扎段头")
	}
	if !strings.Contains(system, "## 技能：security-ssh-attack") {
		t.Fatal("钉扎段缺技能全文")
	}
	if containsStr(onDemand2, "security-ssh-attack") {
		t.Fatalf("钉扎技能应移出 on_demand 名单: %v", onDemand2)
	}
	if segs["skills_pinned"] == 0 {
		t.Fatalf("构成条缺 skills_pinned 段: %v", segs)
	}
}

func TestAssemblePinnedDedupAndGhost(t *testing.T) {
	r := pinnedSeedRunner(t)
	def, _ := r.reg.Get("specialists/security-assistant")
	// 同名重复钉扎只出现一次技能全文
	system, _, _, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1",
		PinnedSkills: []string{"security-ssh-attack", "security-ssh-attack"}})
	if got := strings.Count(system, "## 技能：security-ssh-attack"); got != 1 {
		t.Fatalf("同名钉扎应去重: %d 次", got)
	}
	// 库缺失技能：跳过（回落自由委派），不炸不注入
	system, _, _, _ = r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1",
		PinnedSkills: []string{"ghost-sop"}})
	if strings.Contains(system, "ghost-sop") {
		t.Fatal("缺失技能不应注入")
	}
	if strings.Contains(system, pinnedSkillHeader) {
		t.Fatal("全部缺失时不应出现钉扎段头")
	}
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
