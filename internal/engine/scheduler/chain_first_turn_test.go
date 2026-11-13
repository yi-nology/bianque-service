package scheduler

// 链首轮显式分发忠于链（2026-10-01 215 实弹修复件）：运行按钮/告警链路由创建的
// entry=chain 会话，首轮输入是链自己的载荷——即使命中其他专家的路由词（快查链输入
// 「快速体检」含巡检专家 P1 词「体检」）也不得逃逸改派；路由词出域语义只适用于
// 追问轮（history!=""，2026-09-28 拍板方案 B 的本义）。概念题逃逸不分轮次。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func chainLoyalFixture(t *testing.T) (*Scheduler, string) {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	ir, err := intent.NewIntentRouter(nil, reg.Routing())
	if err != nil {
		t.Fatalf("意图路由构建失败: %v", err)
	}
	packChain := "workflow/t-pack-audit" // 包链形态 slug（非 custom 前缀）
	// 生产装配（run.go）同款接线：出域层的「绑定对象是链」判定与直派分支同语义。
	ir.SetChainProbe(func(slug string) bool { return slug == packChain })
	s := New(contract.Deps{Intent: ir, Chains: map[string]*agents.ChainDef{packChain: {Slug: packChain}}})
	return s, packChain
}

func TestClassifyForChainFirstTurnLoyal(t *testing.T) {
	s, packChain := chainLoyalFixture(t)
	sess := &model.Session{PinnedExpert: packChain, Entry: "chain"}

	// 首轮（history=""）：输入含其他专家 P1 路由词「体检」→ 仍直派链，不被劫。
	d := s.Dispatcher().ClassifyFor(context.Background(), sess, "运行按钮验证：快速体检", "")
	if d.Target != packChain || d.Source != "pinned" {
		t.Fatalf("首轮链显式分发应忠于链, got target=%s source=%s", d.Target, d.Source)
	}

	// 追问轮（history!=""）：路由词出域语义照常（2026-09-28 拍板）——改派 system-patrol。
	// 批次三百三十八后出域判据须 rune≥4 显式点名（短泛词守卫），输入用「健康巡检」复合词。
	d2 := s.Dispatcher().ClassifyFor(context.Background(), sess, "帮我做一次健康巡检", "【跨轮历史】此前运行了快查链")
	if d2.Target == packChain {
		t.Fatalf("追问轮路由词应照常出域, got 仍直派链 (target=%s source=%s)", d2.Target, d2.Source)
	}

	// 概念题首轮照常逃逸自答（09-28 拍板不回退；自答无派发副作用）。
	d3 := s.Dispatcher().ClassifyFor(context.Background(), sess, "什么是 load average", "")
	if d3.Target == packChain {
		t.Fatalf("概念题应照常逃逸自答, got 直派链 (target=%s)", d3.Target)
	}
}
