// 追问轮编排器选路面测试（批次一百一十八 F 项）：stay 保持粘性 / 转派其他专家 /
// 链候选 / 词表仲裁翻案 / 无 LLM 确定性部署零行为变化。
package scheduler_test

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
)

// followupRouter 装配带 stub 模型的路由器（追问轮面只在该模型非 nil 时激活）。
func followupRouter(t *testing.T, reply string) *scheduler.IntentRouter {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: reply}
	r, err := scheduler.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestFollowupStayKeepsPinned 粘性会话追问轮：LLM 选 stay → 保持绑定专家（零转派）。
func TestFollowupStayKeepsPinned(t *testing.T) {
	r := followupRouter(t, `{"route":"stay","confidence":0.9,"reason":"继续内存话题"}`)
	dec := r.ClassifyPinned(context.Background(), "那CPU侧呢", "specialists/memory-analysis", "上一轮在查内存泄漏")
	if dec.Target != "specialists/memory-analysis" {
		t.Fatalf("stay 应保持粘性，got %s（%s）", dec.Target, dec.Reason)
	}
}

// TestFollowupSwitchesExpert 粘性会话追问轮：LLM 判转派 → 换专家（转派是显式动作）。
func TestFollowupSwitchesExpert(t *testing.T) {
	r := followupRouter(t, `{"route":"k8s-health","confidence":0.85,"reason":"转入集群面"}`)
	dec := r.ClassifyPinned(context.Background(), "顺便看下集群 pod 状态", "specialists/memory-analysis", "上一轮在查内存泄漏")
	if dec.Target != "specialists/k8s-health" {
		t.Fatalf("LLM 转派应生效，got %s（%s）", dec.Target, dec.Reason)
	}
}

// TestFollowupChainCandidate 链候选：追问轮点名另一条链 → 直达链 slug（链从「不可路由」
// 变为追问轮可路由——首轮确定性入口不变）。
func TestFollowupChainCandidate(t *testing.T) {
	r := followupRouter(t, `{"route":"chain:host-quick-audit","confidence":0.9,"reason":"点名快查链"}`)
	r.SetChainCatalog(func() []scheduler.ChainRoute {
		return []scheduler.ChainRoute{{Slug: "workflow/host-quick-audit", Desc: "主机快查链", Priority: "P3"}}
	})
	dec := r.Classify(context.Background(), "跑一下主机快查", "上一轮结论")
	if dec.Target != "workflow/host-quick-audit" {
		t.Fatalf("追问轮链候选应可达，got %s（%s）", dec.Target, dec.Reason)
	}
}

// TestFollowupKeywordArbitration 词表仲裁兜底：LLM 选 stay，但输入显式命中严格更高优先级
// 词表（巡检 P1「体检」> 内存域 P6）→ 词表翻案（与既有出域语义同向）。
func TestFollowupKeywordArbitration(t *testing.T) {
	r := followupRouter(t, `{"route":"stay","confidence":0.9,"reason":"继续"}`)
	dec := r.ClassifyPinned(context.Background(), "顺便做个全面体检", "specialists/memory-analysis", "上一轮在查内存")
	if dec.Target != "workflow/system-patrol" {
		t.Fatalf("高优词表应翻案 stay，got %s（%s）", dec.Target, dec.Reason)
	}
	if !dec.Arbitrated {
		t.Fatal("仲裁翻案应置 Arbitrated（观测计数依赖）")
	}
}

// TestFollowupLLMErrorFallsBack 分类失败（不可解析回复）→ 落粘性直派（确定性路径韧性）。
func TestFollowupLLMErrorFallsBack(t *testing.T) {
	r := followupRouter(t, `这不是JSON`)
	dec := r.ClassifyPinned(context.Background(), "那CPU侧呢", "specialists/memory-analysis", "上一轮在查内存泄漏")
	if dec.Source != "pinned" || dec.Target != "specialists/memory-analysis" {
		t.Fatalf("低置信/失败应落粘性直派，got source=%s target=%s", dec.Source, dec.Target)
	}
}

// TestFirstRoundSkipsFollowupFace 首轮（无 history）不走追问轮面：粘性判定照旧
// （stub 的 stay 回复若被首轮消费说明面误激活——首轮无 history 时 stay 不在候选）。
func TestFirstRoundSkipsFollowupFace(t *testing.T) {
	r := followupRouter(t, `{"route":"stay","confidence":0.9,"reason":"不应被消费"}`)
	dec := r.ClassifyPinned(context.Background(), "内存泄漏再帮我看下", "specialists/memory-analysis")
	if dec.Source != "pinned" {
		t.Fatalf("首轮应走粘性直派（非追问轮面），got source=%s（%s）", dec.Source, dec.Reason)
	}
}
