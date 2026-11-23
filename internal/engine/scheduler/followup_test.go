// 追问轮编排器选路面测试（批次一百一十八 F 项）：stay 保持粘性 / 转派其他专家 /
// 链候选 / 词表仲裁翻案 / 无 LLM 确定性部署零行为变化。
package scheduler_test

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
)

// pinnedFixture 本文件粘性追问用例钉的专家。**必须在册**：未登记 slug 被视为启用
// （注册表是它的错误路径），钉一个已退役的 slug 用例照样绿、却走的是「路由表里没有
// 该条目」的退化路径——批六百六十一 obs-insight 退役时实弹（原夹具
// imports/obs-insight-analyst）。故装配期机械校验：退役即红，换同构在册 slug。
const pinnedFixture = "imports/om-gitlab-ci-analyst"

// followupRouter 装配带 stub 模型的路由器（追问轮面只在该模型非 nil 时激活）。
func followupRouter(t *testing.T, reply string) *scheduler.IntentRouter {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Get(pinnedFixture); !ok {
		t.Fatalf("夹具钉专家 %s 不在册（已退役？换同构在册 slug，勿让用例走退化路径）", pinnedFixture)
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

// 追问延续守卫（批次三百三十八追加一，sess-1013-d58e4c6v 实弹回归钉）：LLM 带历史
// 判 stay 且疑问/分析延续构式在场时，rune<4 短泛词（异常/为什么/原因）失仲裁权——
// 钉专家追问不被话题内诊断措辞翻掉改绑。
// 夹具钉专家：实弹 slug 是 imports/obs-insight-analyst（批六百六十一 obs-insight 包退役
// 删除后不在册——未登记 slug 被视为启用，钉它仍绿但走的是退化路径），故换同构在册的
// imports/om-gitlab-ci-analyst（imports/* / P3 / tooling，路由词与本组用例输入零交集）。
func TestFollowupStayContinuationGuard(t *testing.T) {
	r := followupRouter(t, `{"route":"stay","confidence":0.88,"reason":"延续 gateway 话题"}`)
	dec := r.ClassifyPinned(context.Background(),
		"这些 pod 为什么是这个运行状态？有没有什么异常，帮我分析下原因",
		pinnedFixture, "上一轮在查 insights-mcp-gateway 后端 pod")
	if dec.Target != pinnedFixture || dec.Arbitrated {
		t.Fatalf("延续构式在场短泛词不得翻案 stay, got %s arbitrated=%v（%s）",
			dec.Target, dec.Arbitrated, dec.Reason)
	}
	guarded := false
	for _, n := range dec.Trace {
		if n.Label == "追问延续守卫" {
			guarded = true
		}
	}
	if !guarded {
		t.Fatalf("守卫触发应落决策树留痕, trace=%+v", dec.Trace)
	}
}

// 延续构式在场不豁免 rune≥4 复合词：「健康巡检」显式点名照旧仲裁翻案 stay
// （用户真想换域时复合词通道保持畅通）。
func TestFollowupContinuationGuardKeepsCompoundArbitration(t *testing.T) {
	r := followupRouter(t, `{"route":"stay","confidence":0.9,"reason":"继续"}`)
	dec := r.ClassifyPinned(context.Background(),
		"为什么要等这么久？算了，先帮我做一次健康巡检",
		pinnedFixture, "上一轮在查网关")
	if dec.Target != "workflow/system-patrol" || !dec.Arbitrated {
		t.Fatalf("复合词「健康巡检」仲裁权应保留, got %s arbitrated=%v（%s）",
			dec.Target, dec.Arbitrated, dec.Reason)
	}
}

// 守卫覆盖追问面转派分支（追加一复测实弹形态：LLM 未判 stay 而是转派 k8s-health
// 0.95，2 字「异常」P1 仍不得仲裁翻案——带全量历史的 LLM 判定同属高信息量判定）。
func TestFollowupContinuationGuardCoversExpertRoute(t *testing.T) {
	r := followupRouter(t, `{"route":"k8s-health","confidence":0.95,"reason":"K8s 状态查询"}`)
	dec := r.ClassifyPinned(context.Background(),
		"这些 pod 为什么是这个运行状态？有没有什么异常，帮我分析下原因",
		pinnedFixture, "上一轮在查 insights-mcp-gateway 后端 pod")
	if dec.Arbitrated || dec.Target != "specialists/k8s-health" {
		t.Fatalf("延续构式在场短词不得仲裁，LLM 转派判定应保留, got %s arbitrated=%v（%s）",
			dec.Target, dec.Arbitrated, dec.Reason)
	}
}

// 无延续构式的专家转派轮零变化：短词「告警」P1 仲裁照旧翻案（正常域竞争，
// 守卫只吃「疑问/分析延续构式在场」的粘性追问形态）。
func TestFollowupExpertRouteNoCueKeepsArbitration(t *testing.T) {
	r := followupRouter(t, `{"route":"k8s-health","confidence":0.95,"reason":"看告警"}`)
	dec := r.ClassifyPinned(context.Background(),
		"顺便把最近的告警也梳理下", pinnedFixture, "上一轮在查网关")
	if dec.Target != "workflow/fault-diagnosis" || !dec.Arbitrated {
		t.Fatalf("无构式仲裁应照旧, got %s arbitrated=%v（%s）",
			dec.Target, dec.Arbitrated, dec.Reason)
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
