package scheduler

// 批720 B 面：绑定面校验下沉引擎的判据（原 session_svc.ValidateExpertSlug
// 逐字迁移——错误文案一字不改，service 层按文案断言的契约测试零漂移）。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func newSlugFixture(t *testing.T) *Scheduler {
	t.Helper()
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/a", Name: "可用专家", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1},
		{Slug: "specialists/off", Name: "停用专家", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1},
		{Slug: "specialists/stub", Name: "占位专家", Layer: "expert", Kind: agents.KindStub,
			MaxIterations: 1},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	plug := agents.NewPlugboard(
		[]string{"specialists/a", "specialists/off", "specialists/stub"},
		map[string]bool{"specialists/off": true})
	chains := map[string]*agents.ChainDef{"workflow/custom/c1": {Slug: "workflow/custom/c1"}}
	return New(Deps{Reg: reg, Plug: plug, Chains: chains})
}

func TestValidateExpertSlug(t *testing.T) {
	s := newSlugFixture(t)

	if err := s.ValidateExpertSlug(""); err != nil {
		t.Fatalf("空 slug 放行: %v", err)
	}
	if err := s.ValidateExpertSlug("workflow/custom/c1"); err != nil {
		t.Fatalf("链视图成员放行: %v", err)
	}
	if err := s.ValidateExpertSlug("workflow/custom/missing"); err == nil ||
		!strings.Contains(err.Error(), "不存在或已停用") {
		t.Fatalf("custom 前缀无视图行应拒: %v", err)
	}
	if err := s.ValidateExpertSlug("specialists/unknown"); err == nil ||
		!strings.Contains(err.Error(), "未注册专家") {
		t.Fatalf("未知 slug 应拒: %v", err)
	}
	if err := s.ValidateExpertSlug("specialists/stub"); err == nil ||
		!strings.Contains(err.Error(), "stub 占位") {
		t.Fatalf("stub 占位应拒: %v", err)
	}
	// 判定序与原 session 版一致：stub 占位判定在插拔之前——被停用的 stub 报
	// 「stub 占位」而不是「已停用」。
	if err := s.ValidateExpertSlug("specialists/off"); err == nil ||
		!strings.Contains(err.Error(), "已停用") {
		t.Fatalf("插拔停用应拒: %v", err)
	}
	if err := s.ValidateExpertSlug("specialists/a"); err != nil {
		t.Fatalf("在册且启用应放行: %v", err)
	}
}

func TestHasChainSlug(t *testing.T) {
	s := newSlugFixture(t)
	if !s.HasChainSlug("workflow/custom/c1") {
		t.Fatal("链视图成员应命中")
	}
	if s.HasChainSlug("specialists/a") {
		t.Fatal("专家 slug 不是链")
	}
	if New(Deps{Reg: nil, Plug: nil, Chains: nil}).HasChainSlug("x") {
		t.Fatal("链视图 nil 恒 false")
	}
}
