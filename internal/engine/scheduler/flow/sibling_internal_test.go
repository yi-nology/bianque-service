package flow

// 同域兄弟专家选择（粘性失败改派用）：按 slug 稳定选首个、禁用顺延、全禁用空串、
// 未注册空串。

import (
	"context"
	"testing"
	"testing/fstest"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func TestSiblingInDomain(t *testing.T) {
	mf := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	fs := fstest.MapFS{
		"_shared/agents.yaml":          mf("api_version: 1\nroute_groups: [kubernetes]\n"),
		"_shared/scheduler.yaml":       mf("slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n"),
		"_shared/fault-diagnosis.yaml": mf("slug: workflow/fault-diagnosis\nname: 诊断\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-plan.yaml":       mf("slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-execute.yaml":    mf("slug: workflow/heal-execute\nname: 执行\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/change-control.yaml":  mf("slug: compliance/change-control\nname: 变更\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/post-verify.yaml":     mf("slug: compliance/post-verify\nname: 验证\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/ask-ops.yaml":         mf("slug: platform/ask-ops\nname: 问答\nlayer: support\nkind: engine\npluggable: false\n"),
		"k8s/pack.yaml":                mf("api_version: 1\nname: k8s\nversion: 1.0.0\n"),
		"_shared/security-guard.yaml":  mf("slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: kubernetes\nroute_keywords: [入侵检测]\n"),
		"_shared/plan.yaml":            mf("slug: specialists/plan\nname: 方案\nlayer: expert\nkind: engine\nroute_priority: P3\nroute_group: kubernetes\nroute_keywords: [修复方案]\n"),
		"_shared/tune.yaml":            mf("slug: specialists/tune\nname: 调优\nlayer: expert\nkind: engine\nroute_priority: P2\nroute_group: kubernetes\nroute_keywords: [性能调优]\n"),
		"_shared/kb.yaml":              mf("slug: specialists/kb\nname: 知识\nlayer: expert\nkind: engine\nroute_priority: P4\nroute_group: kubernetes\nroute_keywords: [知识库检索]\n"),
		"k8s/pod/agent.yaml":           mf("slug: specialists/pod\nname: Pod\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: kubernetes\nsymptoms: [pod重启]\n"),

		"k8s/health/agent.yaml": mf("slug: specialists/k8s-health\nname: 健康\nlayer: expert\nkind: llm\nmax_iterations: 5\nprompt_file: prompt.md\nroute_priority: P1\nroute_group: kubernetes\nroute_keywords: [k8s健康]\n"),
		"k8s/health/prompt.md":  mf("# 健康专家\n"),
		"k8s/emp1/agent.yaml":   mf("slug: imports/k8s-emp1\nname: 员工一\nlayer: expert\nkind: llm\nmax_iterations: 5\nprompt_file: prompt.md\nroute_priority: P6\nroute_group: kubernetes\nroute_keywords: [员工一]\n"),
		"k8s/emp1/prompt.md":    mf("# 员工一\n"),
		"k8s/emp2/agent.yaml":   mf("slug: imports/k8s-emp2\nname: 员工二\nlayer: expert\nkind: llm\nmax_iterations: 5\nprompt_file: prompt.md\nroute_priority: P6\nroute_group: kubernetes\nroute_keywords: [员工二]\n"),
		"k8s/emp2/prompt.md":    mf("# 员工二\n"),
	}
	out, err := agents.LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	s := newFakeCore(&contract.Deps{Reg: out.Reg, Plug: agents.NewPlugboard(out.Reg.Slugs(), nil)})

	if got := s.siblingInDomain(context.Background(), "specialists/k8s-health"); got != "imports/k8s-emp1" {
		t.Fatalf("同组应按 slug 稳定选首个: %q", got)
	}
	// emp1 禁用 → 顺延 emp2。
	plug2 := agents.NewPlugboard(out.Reg.Slugs(), map[string]bool{"imports/k8s-emp1": true})
	s2 := newFakeCore(&contract.Deps{Reg: out.Reg, Plug: plug2})
	if got := s2.siblingInDomain(context.Background(), "specialists/k8s-health"); got != "imports/k8s-emp2" {
		t.Fatalf("禁用后应顺延: %q", got)
	}
	// 全禁用 → 空串（不改派）。
	plug3 := agents.NewPlugboard(out.Reg.Slugs(), map[string]bool{"imports/k8s-emp1": true, "imports/k8s-emp2": true})
	s3 := newFakeCore(&contract.Deps{Reg: out.Reg, Plug: plug3})
	if got := s3.siblingInDomain(context.Background(), "specialists/k8s-health"); got != "" {
		t.Fatalf("全禁用应返回空: %q", got)
	}
	// 未注册专家（不存在 slug）→ 空串。
	if got := s.siblingInDomain(context.Background(), "specialists/k8s-health-notexist"); got != "" {
		t.Fatalf("未注册应返回空: %q", got)
	}
}
