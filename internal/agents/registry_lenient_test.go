package agents_test

// 注册表**容错增量合并**组（批次四百六十八）：坏 def 只跳过自己，不塌全局。
//
// # 这组用例钉住的生产故障（2026-10-30 实弹，215 生产）
//
// `chain-starter` 包被管理员停用 ⇒ 其专家 `imports/starter-analyst` 不注册 ⇒
// 自定义链 `workflow/custom/host-patrol` 的合成链顶 allow 边悬空 ⇒
// 严格版 `WithExtraDefs` 走 `NewRegistry` 的**全表级**悬空校验 ⇒ 整个注册表构建失败 ⇒
// 调用方 fail-open 回落基座 ⇒ **一条链顶 def 都没进 Guard** ⇒
// **所有**自定义链的 agent 节点派发全被拒（reason=not_allowed）。
//
// 症状极具迷惑性：用户看到的是「106 链跑不出专家」，真凶却是另一条链引用了
// 一个被停用包里的示例专家（`imports/starter-analyst`）。
//
// # 判据设计（防「断言写反」与「打错量」）
//
// 断言打在**真正被读取的量**上：不是「err == nil」，而是
//   ①好链的链顶**确实进了注册表**（reg.Get 能取到，且其 DispatchAllow 含叶子专家）；
//   ②坏链**确实没进**（Get 取不到）；
//   ③跳过清单**点名了坏链与坏目标**（否则运维无从知道哪条链坏了）。
//
// 反向验证：把 `WithExtraDefsLenient` 改回严格版（整体失败）⇒ ①必红。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// lenientBase 基座注册表：两个已注册专家 + 合议链顶。
func lenientBase(t *testing.T) *agents.Registry {
	t.Helper()
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/k8s-health", Name: "K8s 健康分析专家", Layer: "expert",
			Kind: agents.KindLLM, PromptFile: "prompt.md", MaxIterations: 8},
		{Slug: "platform/terminal-assistant", Name: "终端助手", Layer: "primary",
			Kind: agents.KindLLM, PromptFile: "prompt.md", MaxIterations: 8},
		{Slug: "workflow/verdict-judge", Name: "合议", Layer: "flow", Kind: agents.KindEngine},
	}, 5)
	if err != nil {
		t.Fatalf("基座注册表应构建成功: %v", err)
	}
	return reg
}

// goodChainTop 好链的链顶（叶子=已注册专家）。
func goodChainTop(slug, leaf string) *agents.AgentDef {
	return &agents.AgentDef{
		Slug: slug, Name: "好链", Layer: "flow", Kind: agents.KindEngine,
		DispatchAllow: []string{leaf, "workflow/verdict-judge"},
	}
}

// badChainTop 坏链的链顶（叶子=**未注册**专家，模拟被停用包里的示例专家）。
func badChainTop(slug, missing string) *agents.AgentDef {
	return &agents.AgentDef{
		Slug: slug, Name: "坏链", Layer: "flow", Kind: agents.KindEngine,
		DispatchAllow: []string{missing, "workflow/verdict-judge"},
	}
}

// TestLenientMergeBadDefDoesNotCollapseGlobal 核心不变量：
// 一条坏 def **不得**让好链失去派发边（生产故障的根因面）。
func TestLenientMergeBadDefDoesNotCollapseGlobal(t *testing.T) {
	base := lenientBase(t)
	good := goodChainTop("workflow/custom/106-k8s-daily-health-inspection", "specialists/k8s-health")
	bad := badChainTop("workflow/custom/host-patrol", "imports/starter-analyst")

	merged, skipped := base.WithExtraDefsLenient([]*agents.AgentDef{good, bad})

	// ① 好链的链顶进了注册表（这是生产故障时塌掉的那一块）。
	def, ok := merged.Get("workflow/custom/106-k8s-daily-health-inspection")
	if !ok {
		t.Fatalf("好链链顶未进注册表（坏链塌掉了全局）")
	}
	// 且它的派发边含叶子专家 —— Guard 靠这条边放行。
	hasLeaf := false
	for _, s := range def.DispatchAllow {
		if s == "specialists/k8s-health" {
			hasLeaf = true
		}
	}
	if !hasLeaf {
		t.Fatalf("好链派发边缺叶子专家: %v", def.DispatchAllow)
	}

	// ② 坏链没进注册表（它引用不存在的专家，不该拿到派发边）。
	if _, ok := merged.Get("workflow/custom/host-patrol"); ok {
		t.Fatalf("坏链不应进注册表（引用了未注册专家）")
	}

	// ③ 跳过清单点名坏链与坏目标（运维据此知道哪条链坏了）。
	if len(skipped) != 1 {
		t.Fatalf("跳过清单应有 1 条，实得 %d 条: %+v", len(skipped), skipped)
	}
	if skipped[0].Slug != "workflow/custom/host-patrol" {
		t.Fatalf("跳过项应为坏链，实得 %q", skipped[0].Slug)
	}
	if !strings.Contains(skipped[0].Reason, "imports/starter-analyst") {
		t.Fatalf("跳过原因应点名未注册目标，实得 %q", skipped[0].Reason)
	}
}

// TestLenientMergeKeepsBaseIntact 无额外 def 时返回原注册表（零改动语义）。
func TestLenientMergeKeepsBaseIntact(t *testing.T) {
	base := lenientBase(t)
	merged, skipped := base.WithExtraDefsLenient(nil)
	if len(skipped) != 0 {
		t.Fatalf("无额外 def 不应有跳过项: %+v", skipped)
	}
	if merged != base {
		t.Fatalf("无额外 def 应原样返回基座")
	}
}

// TestLenientMergeSkipsOnlyBadOne 多条链共存时，只有坏的那条被跳过。
func TestLenientMergeSkipsOnlyBadOne(t *testing.T) {
	base := lenientBase(t)
	goodA := goodChainTop("workflow/custom/a", "specialists/k8s-health")
	goodB := goodChainTop("workflow/custom/b", "platform/terminal-assistant")
	bad := badChainTop("workflow/custom/bad", "imports/starter-analyst")

	merged, skipped := base.WithExtraDefsLenient([]*agents.AgentDef{goodA, bad, goodB})

	for _, want := range []string{"workflow/custom/a", "workflow/custom/b"} {
		if _, ok := merged.Get(want); !ok {
			t.Fatalf("好链 %s 未进注册表", want)
		}
	}
	if _, ok := merged.Get("workflow/custom/bad"); ok {
		t.Fatalf("坏链不应进注册表")
	}
	if len(skipped) != 1 || skipped[0].Slug != "workflow/custom/bad" {
		t.Fatalf("应只跳过坏链一条，实得 %+v", skipped)
	}
}

// TestLenientMergeSkipsDuplicateSlug 重名 def 跳过后来者（不改已并入的）。
func TestLenientMergeSkipsDuplicateSlug(t *testing.T) {
	base := lenientBase(t)
	first := goodChainTop("workflow/custom/dup", "specialists/k8s-health")
	second := goodChainTop("workflow/custom/dup", "platform/terminal-assistant")

	merged, skipped := base.WithExtraDefsLenient([]*agents.AgentDef{first, second})

	def, ok := merged.Get("workflow/custom/dup")
	if !ok {
		t.Fatalf("首个 def 应进注册表")
	}
	// 先来的那份不受后来者影响。
	hasFirst := false
	for _, s := range def.DispatchAllow {
		if s == "specialists/k8s-health" {
			hasFirst = true
		}
	}
	if !hasFirst {
		t.Fatalf("先并入的 def 不应被后来者覆盖: %v", def.DispatchAllow)
	}
	if len(skipped) != 1 {
		t.Fatalf("重名应产生 1 条跳过记录，实得 %+v", skipped)
	}
}

// TestLenientMergeAllBadStillKeepsBase 全部 def 都坏时，基座**完好**（不是 nil）。
//
// 这一条钉的是「fail-open 回落的正确形态」：原实现回落基座是对的，
// 但它回落时**丢了所有好链**；现在全坏也只丢额外 def，基座专家照常可用。
func TestLenientMergeAllBadStillKeepsBase(t *testing.T) {
	base := lenientBase(t)
	bad := badChainTop("workflow/custom/bad", "imports/starter-analyst")

	merged, skipped := base.WithExtraDefsLenient([]*agents.AgentDef{bad})

	if merged == nil {
		t.Fatalf("全坏时不得返回 nil 注册表")
	}
	if _, ok := merged.Get("specialists/k8s-health"); !ok {
		t.Fatalf("基座专家不应受影响")
	}
	if len(skipped) != 1 {
		t.Fatalf("应跳过坏 def 一条，实得 %+v", skipped)
	}
}
