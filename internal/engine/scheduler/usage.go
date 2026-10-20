package scheduler

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	akllm "github.com/oagentkit/llm"
	"github.com/yi-nology/agent-harness/eventbus"
)

// LLM 用量记账与计价（llm_usage 唯一出口）。

// PublishUsage llm_usage 事件唯一出口（eino callbacks 在 LLM 调用结束的线程上同步回调）：
// 先累加会话汇总三列（C2，列表页零成本显示成本摘要——用量已真实发生，先记账再广播），
// 再走 pub() 落库+广播。两写非同一事务：崩溃窗口内汇总列与事件流可能偏差一帧，明细以事件流为准。
func (s *Scheduler) PublishUsage(rec llm.UsageRecord) {
	payload := map[string]any{
		"agent": rec.Agent, "model": rec.Model,
		"prompt_tokens": rec.PromptTokens, "completion_tokens": rec.CompletionTokens,
		"total_tokens": rec.TotalTokens, "cached_tokens": rec.CachedTokens,
		"reasoning_tokens": rec.ReasoningTokens, "duration_ms": rec.DurationMS,
	}
	cost, priceStatus := s.ctxpack().priceOf(rec.Model, rec.PromptTokens, rec.CompletionTokens)
	if cost > 0 {
		payload["cost_usd"] = cost
	}
	if priceStatus == akllm.PriceUnpriced {
		// 「价格未知」显性化：cost_usd 缺省即「没有成本数字」，而它既可能是
		// 「免费模型」也可能是「运维没配价」——后者是账目缺口，事件面留痕 +
		// 指标面可告警（bianque_llm_unpriced_calls_total）。
		payload["cost_unpriced"] = true
		metrics.ObserveLLMUnpriced(rec.Model)
	}
	if rec.FinishReason != "" {
		payload["finish_reason"] = rec.FinishReason
	}
	if rec.Iteration > 0 {
		payload["iteration"] = rec.Iteration
	}
	// GenAI 语义约定指标（批次一百八十八 R6a）：gen_ai.* 标准名供外部生态抓取；
	// cached 单列=缓存命中率观测基线（R11 prompt 缓存利用前置）。
	metrics.ObserveGenAIUsage(rec.Model, rec.PromptTokens, rec.CachedTokens, rec.CompletionTokens,
		float64(rec.DurationMS)/1000)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := repo.AddSessionUsage(ctx, s.d().DB, rec.SessionID,
		int64(rec.PromptTokens), int64(rec.CompletionTokens), cost); err != nil {
		s.logf("会话用量累加失败: session=%s err=%v", rec.SessionID, err)
	}
	s.Publisher().Pub(rec.SessionID, rec.CaseID, rec.StepID, eventbus.EventLLMUsage, "info", payload)
}

// priceOf 按模型名匹配定价表估算单次调用成本（USD），并返回**计价状态**。
//
// 口径（与 conf llm.pricing 的声明一致）：**只认运维显式配过的键**。
// oagentkit/llm v0.13.0 的 PriceTable 内建了参考价表（2026-10-20 快照，文件头
// 明说「必然滞后于厂商公告」）——若直接采信内建价，会把「运维没配价的模型」
// 变成有成本的，与 conf 声明「配了控制台才显示成本估算」相悖。故查表后按命中键
// 回查运维 map：查不到即「未配价」→ 0（不阻塞记账，与存量口径一致）。
//
// 顺带修掉旧 PriceOf 的「最长前缀回落」：同主干异价 SKU（gpt-4o-mini 命中
// gpt-4o）会被静默误定价——上游新查价 API 有意不再提供该行为，本仓同步跟上。
// 归一化（去部署前缀 / 去日期后缀）保留：运维配 `mimo-v2.5-pro` 仍能盖住
// `mimo-v2.5-pro-20250101` 这类变体。
//
// # 为什么要返回计价状态而不是只返回成本（台账 §4.3 #19 成本完备性）
//
// 「价格未知」与「成本为 0」在 cost_usd 上**不可区分**：0 可能是免费模型，
// 也可能是运维没配价。前者不是问题，后者是**账目缺口**——成本账是空的，
// 而运维看到的是「成本 0」，无从知道是「没花钱」还是「没计价」。
// 上游 oagentkit/llm 的 PriceStatus（PricePriced/PriceUnpriced）正是这条语义，
// 本仓直接采用它的类型，判定面与上游一致（不再自造布尔）。
func (cx *compactor) priceOf(model string, prompt, completion int) (float64, akllm.PriceStatus) {
	pricing := make(map[string]akllm.Price, len(cx.d().Pricing))
	for name, p := range cx.d().Pricing {
		pricing[name] = akllm.Price{InputPerM: p.InputPerM, OutputPerM: p.OutputPerM}
	}
	if len(pricing) == 0 {
		return 0, akllm.PriceUnpriced
	}
	price, hit := akllm.NewPriceTable(pricing).Lookup(model)
	if !hit.Found() {
		return 0, akllm.PriceUnpriced
	}
	// 只认运维显式配过的键：内建参考价不进本仓成本口径（见上方口径说明）。
	if _, ok := pricing[hit.Key]; !ok {
		return 0, akllm.PriceUnpriced
	}
	return price.CostOf(prompt, completion), akllm.PricePriced
}

// UnpricedModels 返回给定模型中**未被生效定价覆盖**的那些（去重，保持入参顺序）。
//
// 判据与 priceOf 同源（「只认运维显式配过的键」+ 上游归一化查价），故启动期的
// 「哪些模型没配价」提示与运行期的计价状态**不会各说各话**——两处口径漂移过一次
// 就足以让运维对着两个互相矛盾的结论排查。
//
// 运维显式把某模型配成 0 单价（免费模型）时算**已定价**：那是明确的意图，
// 不是缺口。
func UnpricedModels(pricing map[string]ModelPricing, models []string) []string {
	if len(pricing) == 0 || len(models) == 0 {
		return dedupModels(models, func(string) bool { return true })
	}
	ops := make(map[string]akllm.Price, len(pricing))
	for name, p := range pricing {
		ops[name] = akllm.Price{InputPerM: p.InputPerM, OutputPerM: p.OutputPerM}
	}
	table := akllm.NewPriceTable(ops)
	return dedupModels(models, func(model string) bool {
		_, hit := table.Lookup(model)
		if !hit.Found() {
			return true
		}
		_, ok := ops[hit.Key]
		return !ok
	})
}

// dedupModels 保留入参顺序去重，并挑出谓词判定为「缺价」的模型。
func dedupModels(models []string, missing func(string) bool) []string {
	out := make([]string, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, m := range models {
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		if missing(m) {
			out = append(out, m)
		}
	}
	return out
}
