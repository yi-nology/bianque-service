package llm

// 批次二百五十二 会话级选模路由器单测：档案链装配/Resolve 优先级（profile 压过
// thinking、judge 治理件除外）/悬空回落/HasProfile 谓词/mock 与静态路由器零 panic。

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func spec(model string) RoleSpec {
	return RoleSpec{BaseURL: "http://127.0.0.1:1/v1", APIKey: "k", Model: model, Timeout: time.Second}
}

func buildTrio(t *testing.T, fast, deep, judge RoleSpec, named []NamedProfile) *ModelRouter {
	t.Helper()
	r, err := BuildRoleModelRouter(context.Background(), conf.LLMConfig{}, fast, deep, judge, named)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestProfileResolvePrecedence(t *testing.T) {
	r := buildTrio(t, spec("fast-m"), spec("deep-m"), spec("judge-m"), []NamedProfile{
		{Name: "gold", Spec: spec("gold-m")},
		{Name: "silver", Spec: spec("silver-m")},
		{Name: "", Spec: spec("x")},                 // 无名档案跳过
		{Name: "nokey", Spec: RoleSpec{Model: "m"}}, // 缺 key 跳过（选中即可用判据）
	})
	if got := r.ProfileNames(); len(got) != 2 || got[0] != "gold" || got[1] != "silver" {
		t.Fatalf("档案清单不符: %v", got)
	}
	// profile 命中：压过 thinking=on（deep 档）。
	m, name := r.Resolve("specialists/io", "on", "gold")
	if m == nil || name != "gold-m" {
		t.Fatalf("profile 应压过 thinking: %v %s", m, name)
	}
	// 裁决 slug 治理件：judge 优先于用户选模。
	_, name = r.Resolve(JudgeSlug, "", "gold")
	if name != "judge-m" {
		t.Fatalf("judge 链不受会话选模影响: %s", name)
	}
	// 悬空档案：回落既有 thinking 规则。
	_, name = r.Resolve("specialists/io", "on", "ghost")
	if name != "deep-m" {
		t.Fatalf("悬空应回落 thinking 路由: %s", name)
	}
	_, name = r.Resolve("specialists/io", "", "ghost")
	if name != "fast-m" {
		t.Fatalf("悬空 auto 应回落缺省链: %s", name)
	}
	if !r.HasProfile("silver") || r.HasProfile("ghost") || r.HasProfile("nokey") {
		t.Fatal("HasProfile 判定不符")
	}
	if r.ProfileModel("gold") != "gold-m" || r.ProfileModel("ghost") != "" {
		t.Fatal("ProfileModel 归因不符")
	}
}

func TestProfileStaticAndMockRouterSafe(t *testing.T) {
	// 静态/测试路由器无档案 map：选模参数悬空即回落，不 panic（e2e/单测零感知）。
	r := NewStaticRouter(NewMockChatModel())
	if r.HasProfile("anything") || len(r.ProfileNames()) != 0 {
		t.Fatal("静态路由器应无档案")
	}
	_, name := r.Resolve("specialists/io", "on", "ghost")
	if name != "static" {
		t.Fatalf("静态回落不符: %s", name)
	}
	t.Setenv(MockEnv, "1")
	mr, err := BuildRoleModelRouter(context.Background(), conf.LLMConfig{}, spec("m"), RoleSpec{}, RoleSpec{}, []NamedProfile{{Name: "gold", Spec: spec("g")}})
	if err != nil {
		t.Fatal(err)
	}
	if mr.HasProfile("gold") {
		t.Fatal("mock 形态不装配档案链（选中即可用判据保持）")
	}
}

// TestWindowFor 批三百零二：窗口影子表按 Resolve 同一选链优先级回读——profile 压过
// thinking、judge 治理件、前缀路由回落；0=未设（调用侧回落 conf）。
func TestWindowFor(t *testing.T) {
	mk := func(model string, window int) RoleSpec {
		sp := spec(model)
		sp.ContextTokens = window
		return sp
	}
	r := buildTrio(t,
		mk("fast-m", 64000),
		mk("deep-m", 128000),
		mk("judge-m", 32000),
		[]NamedProfile{{Name: "gold", Spec: mk("g", 200000)}, {Name: "bare", Spec: spec("b")}},
	)

	if w := r.WindowFor("specialists/io", "", "gold"); w != 200000 {
		t.Fatalf("profile 应压过一切: %d", w)
	}
	if w := r.WindowFor("specialists/io", "", "bare"); w != 0 {
		t.Fatalf("档案未设窗口应为 0（回落 conf）: %d", w)
	}
	if w := r.WindowFor("specialists/io", "off", ""); w != 64000 {
		t.Fatalf("off=快档窗口: %d", w)
	}
	if w := r.WindowFor("specialists/io", "on", ""); w != 128000 {
		t.Fatalf("on=深度档窗口: %d", w)
	}
	if w := r.WindowFor(JudgeSlug, "", "gold"); w != 32000 {
		t.Fatalf("judge 治理件不随选模漂移: %d", w)
	}
	if w := r.WindowFor("workflow/heal-plan", "", ""); w != 128000 {
		t.Fatalf("强前缀窗口: %d", w)
	}
	if w := r.WindowFor("specialists/io", "", ""); w != 64000 {
		t.Fatalf("缺省回落: %d", w)
	}
}
