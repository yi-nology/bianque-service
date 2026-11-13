package agents

// 链钉技能（spec 2026-09-30-chain-skill-pin）单测：结构校验规则、ChainSkillProblem
// 裁定两态、LoadExperts 装载联动三态（挂摘在位/未挂警告/缺失与版本 fail-fast）。

import (
	"strings"
	"testing"
	"testing/fstest"

	akskill "github.com/oagentkit/skillkit/skill"
	skill "github.com/oagentkit/skillkit/skill"
)

// TestValidateChainStepsSkillRules 结构层：skill 仅 agent 节点、name 必填、
// 钉技能豁免 instruction 必填。
func TestValidateChainStepsSkillRules(t *testing.T) {
	// 非 agent 节点带 skill → 拒绝
	probs := ValidateChainSteps("workflow/custom/x", []ChainStep{{
		Type: "tool", Tool: "ask-ops.check",
		Skill: &skill.Decl{Name: "disk-sop"},
	}})
	if len(probs) == 0 || !strings.Contains(probs[0], "仅 agent 节点支持") {
		t.Fatalf("tool 节点带 skill 应拒绝: %v", probs)
	}
	// skill 缺 name → 拒绝
	probs = ValidateChainSteps("workflow/custom/x", []ChainStep{{
		Agent: "specialists/disk", Skill: &skill.Decl{},
	}})
	if len(probs) == 0 || !containsProbs(probs, "skill 缺 name") {
		t.Fatalf("skill 缺 name 应拒绝: %v", probs)
	}
	// 钉技能 + 无 instruction → 通过（技能即指令）
	probs = ValidateChainSteps("workflow/custom/x", []ChainStep{{
		Agent: "specialists/disk", Skill: &skill.Decl{Name: "disk-sop"},
	}})
	if len(probs) != 0 {
		t.Fatalf("钉技能应豁免 instruction 必填: %v", probs)
	}
}

func containsProbs(probs []string, sub string) bool {
	for _, p := range probs {
		if strings.Contains(p, sub) {
			return true
		}
	}
	return false
}

// pinnedSkillLib 单技能库夹具（static 模式，v1.0.0）。
func pinnedSkillLib(t *testing.T) *akskill.Library {
	t.Helper()
	lib, err := akskill.LoadFromFS(fstest.MapFS{
		"p/skills/disk-sop/SKILL.md": &fstest.MapFile{Data: []byte("---\nname: disk-sop\ndescription: 磁盘 SOP\nversion: 1.0.0\n---\n\n按序执行。\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

// TestChainSkillProblem 裁定两态：存在性/版本=阻断文案；未挂=⚠ 前缀建议；挂摘在位=空。
func TestChainSkillProblem(t *testing.T) {
	lib := pinnedSkillLib(t)
	if p := ChainSkillProblem(lib, nil, skill.Decl{Name: "ghost-sop"}); !strings.Contains(p, "不存在") {
		t.Fatalf("缺失技能应阻断: %q", p)
	}
	if p := ChainSkillProblem(lib, nil, skill.Decl{Name: "disk-sop", Version: ">=2.0.0"}); !strings.Contains(p, "不满足") {
		t.Fatalf("版本不满足应阻断: %q", p)
	}
	if p := ChainSkillProblem(lib, nil, skill.Decl{Name: "disk-sop", Version: ">=1.0.0"}); p != "" {
		t.Fatalf("版本满足不应有问题: %q", p)
	}
	// attached=nil 跳过挂摘检查（专家未注册等场景）
	if p := ChainSkillProblem(lib, nil, skill.Decl{Name: "disk-sop"}); p != "" {
		t.Fatalf("nil 技能集应跳过挂摘检查: %q", p)
	}
	// 未挂 → ⚠ 前缀（blockingProbs 过滤约定）
	p := ChainSkillProblem(lib, []string{"other-sop"}, skill.Decl{Name: "disk-sop"})
	if !strings.HasPrefix(p, "⚠ ") || !strings.Contains(p, "未挂") {
		t.Fatalf("未挂应为 ⚠ 建议: %q", p)
	}
	if p := ChainSkillProblem(lib, []string{"disk-sop"}, skill.Decl{Name: "disk-sop"}); p != "" {
		t.Fatalf("挂摘在位不应有问题: %q", p)
	}
}

// pinnedChainFS 链钉技能装载夹具：k8s 包技能 + pod 专家（可选挂技能）+ 钉技能链。
func pinnedChainFS(podSkills string, chainSkillYAML string) fstest.MapFS {
	fsys := packFS()
	fsys["k8s/skills/disk-sop/SKILL.md"] = mf("---\nname: disk-sop\ndescription: 磁盘 SOP\nversion: 1.0.0\n---\n\n按序执行。\n")
	fsys["k8s/pod/agent.yaml"] = mf("slug: specialists/pod\nname: Pod\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: container\nsymptoms: [pod重启]" + podSkills)
	fsys["k8s/chain.yaml"] = mf("slug: workflow/k8s-diagnosis\nname: K8s链\nroute_priority: P1\nroute_group: container\nroute_keywords: [k8s诊断]\nsteps:\n  - agent: specialists/pod\n" + chainSkillYAML)
	return fsys
}

// TestLoadExpertsPinnedSkillValidation 装载联动三态。
func TestLoadExpertsPinnedSkillValidation(t *testing.T) {
	// 挂摘在位：零警告零错误
	out, err := LoadExperts(pinnedChainFS("\nskills: [disk-sop]\n", "    skill: disk-sop\n"), 8)
	if err != nil {
		t.Fatalf("挂摘在位应装载成功: %v", err)
	}
	for _, d := range out.Diag {
		if d.Code == DiagChainSkillUnattached {
			t.Fatalf("挂摘在位不应警告: %+v", out.Diag)
		}
	}
	// 未挂：装载成功 + chain_skill_unattached 警告
	out, err = LoadExperts(pinnedChainFS("", "    skill: disk-sop\n"), 8)
	if err != nil {
		t.Fatalf("未挂应是警告不是错误: %v", err)
	}
	found := false
	for _, d := range out.Diag {
		if d.Code == DiagChainSkillUnattached {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺 chain_skill_unattached 诊断: %+v", out.Diag)
	}
	// 技能不存在：fail-fast
	if _, err := LoadExperts(pinnedChainFS("", "    skill: ghost-sop\n"), 8); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("缺失技能应 fail-fast: %v", err)
	}
	// 版本区间不满足（映射形态）：fail-fast
	if _, err := LoadExperts(pinnedChainFS("", "    skill: {name: disk-sop, version: '>=2.0.0'}\n"), 8); err == nil || !strings.Contains(err.Error(), "不满足") {
		t.Fatalf("版本不满足应 fail-fast: %v", err)
	}
}
