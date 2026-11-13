package scheduler

// 事件面的成本口径形态（台账 §8.50）。
//
// # 为什么单独钉「事件面」
//
// 计价状态有**两半**：计算面（PriceOf 判定 priced/unpriced/free）已有判据
// （usage_pricing_internal_test.go），但**事件面那半从未被钉过**——逐次
// llm_usage 事件落库后的 payload 长什么样，没有一条用例守着。
//
// 实弹踩坑就在这半：生产实弹里读回的三条 llm_usage 原始 payload **明确带
// `cost_unpriced: true`**，而当时的结论却是「payload 里没有这个字段」——
// 原因不是生产没写，而是**聚合脚本只累加 `cost_usd`、压根没查过这个键**，
// 于是把「没查」当成了「没有」（台账 §8.50 记了这次误报与它的教训）。
//
// # 契约（与前端消费方一一对应）
//
// 消费方是 web/src/utils/usage.ts 的 costVerdict（priced/unpriced/free/unknown 四态）：
//
//	priced   = payload 带 cost_usd（金额可能为 0，那是运维显式配的 0 单价）
//	unpriced = payload 带 cost_unpriced=true（该模型没配单价 → 账目缺口，指标面可告警）
//	free     = 两者都无，且逐次事件到齐（前端用「没看到 unpriced」反推已计价但金额为 0）
//
// ⇒ 后端这两条边界任一被改，前端就会说错话：
//   · 丢掉 unpriced 标志 ⇒ 账目缺口被读成「免费模型」；
//   · 给免费模型也打标志 ⇒ 免费被读成「账目缺口」，运维去查一个不存在的洞。
//
// # 判据形态
//
// 断言**落库后的 payload**（经发布簇的脱敏管道），而不是函数返回值——运维看见的
// 就是这一面。落库面还多一层意义：脱敏管道（logredact / pii / redact.RedactKeys）
// 就在中间，若它哪天把计量字段打码，这条判据会先红。

import (
	"encoding/json"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	ekitmetrics "github.com/oekit/metrics"
	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// usageEventPayload 发一次 LLM 用量记账，回读落库的 llm_usage 事件 payload。
func usageEventPayload(t *testing.T, pricing map[string]contract.ModelPricing, rec llm.UsageRecord) map[string]any {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	s := New(contract.Deps{DB: db, Bus: eventbus.New(), Pricing: pricing})
	rec.SessionID = "s-usage-cost-1"
	s.PublishUsage(rec)

	var evs []model.Event
	db.Where("session_id = ? AND type = ?", rec.SessionID, eventbus.EventLLMUsage).Find(&evs)
	if len(evs) != 1 {
		t.Fatalf("应落 1 条 llm_usage 事件，实得 %d 条", len(evs))
	}
	var p map[string]any
	if err := json.Unmarshal(evs[0].Payload, &p); err != nil {
		t.Fatalf("事件 payload 解析失败: %v（原文 %s）", err, evs[0].Payload)
	}
	return p
}

// TestPublishUsageEventPayloadCostStates 钉住事件面的三态形态。
func TestPublishUsageEventPayloadCostStates(t *testing.T) {
	pricing := map[string]contract.ModelPricing{
		"paid-model": {InputPerM: 1, OutputPerM: 2},
		"free-model": {InputPerM: 0, OutputPerM: 0},
	}

	// ① 已计价：带 cost_usd（1M prompt + 1M completion = 1×1 + 2×1 = 3 美元），不带标志。
	p := usageEventPayload(t, pricing, llm.UsageRecord{
		Agent: "specialists/probe", Model: "paid-model",
		PromptTokens: 1_000_000, CompletionTokens: 1_000_000,
	})
	cost, ok := p["cost_usd"].(float64)
	if !ok || cost != 3 {
		t.Fatalf("已计价事件应带 cost_usd=3: %v", p)
	}
	if _, has := p["cost_unpriced"]; has {
		t.Fatalf("已计价事件不应带 cost_unpriced（否则被读成账目缺口）: %v", p)
	}

	// ② 未配价：带 cost_unpriced=true；**不带** cost_usd——
	//    带了就等于说「这个模型免费」，把账目缺口说成了没花钱。
	p = usageEventPayload(t, pricing, llm.UsageRecord{
		Agent: "specialists/probe", Model: "not-priced-model",
		PromptTokens: 1000, CompletionTokens: 1000,
	})
	if p["cost_unpriced"] != true {
		t.Fatalf("未配价事件应带 cost_unpriced=true: %v", p)
	}
	if _, has := p["cost_usd"]; has {
		t.Fatalf("未配价事件不应带 cost_usd（否则与免费不可区分）: %v", p)
	}

	// ③ 免费模型（运维显式配 0 单价）：**不带** cost_unpriced——
	//    打了标志，运维就会去查一个并不存在的账目缺口。
	p = usageEventPayload(t, pricing, llm.UsageRecord{
		Agent: "specialists/probe", Model: "free-model",
		PromptTokens: 1000, CompletionTokens: 1000,
	})
	if _, has := p["cost_unpriced"]; has {
		t.Fatalf("免费模型事件不应带 cost_unpriced: %v", p)
	}
}

// TestPublishUsageUnpricedRaisesAlertMetric 未配价 ⇒ 告警面（指标）同时抬头。
//
// 为什么事件面与指标面要一起钉：两者是同一语义的两条出口（事件面给运维看、
// 指标面给 Prometheus 告警）。只钉事件面，指标面被摘掉时没人会发现——
// 而指标面正是 §3.1「成本漏配静默记 0」销号时列的依据。
func TestPublishUsageUnpricedRaisesAlertMetric(t *testing.T) {
	const model = "unpriced-metric-probe-model"

	before := unpricedCallsMetric(t, model)
	usageEventPayload(t, map[string]contract.ModelPricing{"paid-model": {InputPerM: 1, OutputPerM: 1}},
		llm.UsageRecord{Agent: "specialists/probe", Model: model, PromptTokens: 100, CompletionTokens: 100})
	after := unpricedCallsMetric(t, model)
	if after != before+1 {
		t.Fatalf("未配价调用应让 bianque_llm_unpriced_calls_total +1: before=%v after=%v", before, after)
	}
}

// unpricedCallsMetric 读回未配价调用计数（按模型标签；未出现过即 0）。
func unpricedCallsMetric(t *testing.T, model string) float64 {
	t.Helper()
	fams, err := ekitmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("指标采集失败: %v", err)
	}
	for _, f := range fams {
		if f.GetName() != "bianque_llm_unpriced_calls_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "model" && l.GetValue() == model {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}
