package scheduler

// 粘性锚点回写单测（spec 2026-09-13-expert-pinned-session）：updatePinned 裁决语义——
// 真专家绑定/改绑、self/websearch 清空、clarify 反问轮不动、无变化不写库。

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"testing"

	"testing/fstest"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestUpdatePinned(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.SessionInput{}, &model.SessionTarget{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const pinned = "specialists/security-assistant"
	sess := &model.Session{SessionID: "s1", PinnedExpert: pinned}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{}

	cases := []struct {
		name string
		dec  Decision
		want string
	}{
		{"出域改绑真专家", Decision{Target: "workflow/system-patrol"}, "workflow/system-patrol"},
		{"落概念自答清空", Decision{Target: TargetSelf}, ""},
		{"落 websearch 清空", Decision{Target: TargetWebSearch}, ""},
		{"clarify 反问轮不动", Decision{Target: TargetSelf, Action: "clarify"}, pinned},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.Model(&model.Session{}).Where("session_id = ?", "s1").
				Update("pinned_expert", pinned).Error; err != nil {
				t.Fatal(err)
			}
			s.Dispatcher().UpdatePinned(ctx, db, sess, tc.dec)
			var got model.Session
			if err := db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
				t.Fatal(err)
			}
			if got.PinnedExpert != tc.want {
				t.Fatalf("want %q got %q", tc.want, got.PinnedExpert)
			}
		})
	}
}

// 同域改派选家（批次五十三续 a 方案）：自建夹具含 kubernetes 组双 P6 员工，
// 验证同组 llm 兄弟选中、组内全禁用返回空、无路由专家返回空。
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
	s := &Scheduler{}
	s.deps.Store(&Deps{Reg: out.Reg, Plug: agents.NewPlugboard(out.Reg.Slugs(), nil)})

	if got := s.flow().siblingInDomain("specialists/k8s-health"); got != "imports/k8s-emp1" {
		t.Fatalf("同组应按 slug 稳定选首个: %q", got)
	}
	// emp1 禁用 → 顺延 emp2。
	s2 := &Scheduler{}
	plug2 := agents.NewPlugboard(out.Reg.Slugs(), map[string]bool{"imports/k8s-emp1": true})
	s2.deps.Store(&Deps{Reg: out.Reg, Plug: plug2})
	if got := s2.flow().siblingInDomain("specialists/k8s-health"); got != "imports/k8s-emp2" {
		t.Fatalf("禁用后应顺延: %q", got)
	}
	// 全禁用 → 空串（不改派）。
	s3 := &Scheduler{}
	plug3 := agents.NewPlugboard(out.Reg.Slugs(), map[string]bool{"imports/k8s-emp1": true, "imports/k8s-emp2": true})
	s3.deps.Store(&Deps{Reg: out.Reg, Plug: plug3})
	if got := s3.flow().siblingInDomain("specialists/k8s-health"); got != "" {
		t.Fatalf("全禁用应返回空: %q", got)
	}
	// 未注册专家（不存在 slug）→ 空串。
	if got := s.flow().siblingInDomain("specialists/k8s-health-notexist"); got != "" {
		t.Fatalf("未注册应返回空: %q", got)
	}
}
