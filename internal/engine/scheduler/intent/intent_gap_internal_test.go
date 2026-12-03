// intent 补测（pkgcov ratchet：internal/engine/scheduler/intent 71.2% vs 基线 73.1%）。
//
// 覆盖面=**未导出面的读回缝**：链候选目录 provider、粘性条目优先级、词表维度全集、
// 确定性模式切换（切模型 ⇒ 作用域缓存代次作废）。这些面只被装配层调用，
// 外部用例（package intent_test）够不着——故本文件走内包测试。
//
// ⚠️ 断言口径：每条用**可区分**的特征值（具体 slug / 具体优先级 / 具体代次），
//
//	不用「只要不报错就算过」——那种断言恒真，是假绿。
package intent

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// gapRouter 真实路由表 + 确定性模式（nil 模型）路由器。
func gapRouter(t *testing.T) *IntentRouter {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("load experts: %v", err)
	}
	r, err := NewIntentRouter(nil, out.Reg.Routing())
	if err != nil {
		t.Fatalf("构造路由器失败: %v", err)
	}
	return r
}

// TestChainCatalogProvider 链候选目录：未注入=无候选；注入后现取现用。
func TestChainCatalogProvider(t *testing.T) {
	r := gapRouter(t)
	if got := r.chainRoutes(); got != nil {
		t.Errorf("未注入 provider 时链候选应为空，实得 %d 条", len(got))
	}
	r.SetChainCatalog(func() []ChainRoute {
		return []ChainRoute{{Slug: "workflow/custom/chain-a", Desc: "链A", Priority: "P2"}}
	})
	got := r.chainRoutes()
	if len(got) != 1 || got[0].Slug != "workflow/custom/chain-a" || got[0].Priority != "P2" {
		t.Errorf("链候选未生效: %+v", got)
	}
}

// TestPinnedPriorityFallsBackToP3 粘性条目优先级：表内取表值，表外回落 P3。
func TestPinnedPriorityFallsBackToP3(t *testing.T) {
	r := gapRouter(t)
	if got := r.pinnedPriority("表外专家"); got != "P3" {
		t.Errorf("表外优先级 = %q，期望 P3", got)
	}
	if e, ok := r.table.BySlug("workflow/fault-diagnosis"); ok {
		if got := r.pinnedPriority("workflow/fault-diagnosis"); got != e.RoutePriority {
			t.Errorf("表内优先级 = %q，期望 %q", got, e.RoutePriority)
		}
	}
}

// TestStdDimsMirrorsRoutingTable 词表维度全集与路由表同源（LLM 槽位合法性校验用）。
func TestStdDimsMirrorsRoutingTable(t *testing.T) {
	r := gapRouter(t)
	dims := r.stdDims()
	if len(dims) == 0 {
		t.Fatal("维度集不应为空")
	}
	want := map[string]bool{}
	for _, d := range r.table.TermDimensions() {
		want[d] = true
	}
	if len(dims) != len(want) {
		t.Errorf("维度集条数 = %d，期望 %d", len(dims), len(want))
	}
	for d := range want {
		if !dims[d] {
			t.Errorf("维度 %q 缺失", d)
		}
	}
}

// TestSetChatModelDeterministicInvalidatesScopeFaces 切确定性模式：LLM 面作废 + 收窄面缓存代次递增。
func TestSetChatModelDeterministicInvalidatesScopeFaces(t *testing.T) {
	r := gapRouter(t)
	before := r.scopeGenNow()
	if err := r.SetChatModel(nil); err != nil {
		t.Fatalf("切确定性模式失败: %v", err)
	}
	if r.face.Load() != nil {
		t.Error("确定性模式不应留 LLM 面")
	}
	if got := r.scopeGenNow(); got <= before {
		t.Errorf("作用域代次 = %d，应大于切换前的 %d（基座面变更须作废收窄面缓存）", got, before)
	}
}
