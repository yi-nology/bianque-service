package scheduler

import (
	"context"
	"github.com/oekit/gormx/tenant"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	akllm "github.com/oagentkit/llm"
	"github.com/yi-nology/goagent-kernel/eventbus"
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
	cost, priceStatus := s.Compactor().PriceOf(rec.Model, rec.PromptTokens, rec.CompletionTokens)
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
	// 批734：记账独立于编排 ctx（防取消丢账）⇒ 裸 ctx 落 default 桶被谓词拦
	// （rev48 实弹 rows=0）⇒ 治理面显式豁免。
	ctx, cancel := context.WithTimeout(tenant.WithoutScope(context.Background()), 5*time.Second)
	defer cancel()
	// #29：未配价调用不再只累加 cost_usd+0（那会让列表把缺口显示成 $0）——单独累计
	// cost_unpriced_calls，汇总面据此给「成本未知/部分未知」。
	if priceStatus == akllm.PriceUnpriced {
		if err := repo.AddSessionUnpricedUsage(ctx, s.d().DB, rec.SessionID,
			int64(rec.PromptTokens), int64(rec.CompletionTokens)); err != nil {
			s.logf("会话用量累加失败（未配价）: session=%s err=%v", rec.SessionID, err)
		}
	} else if err := repo.AddSessionUsage(ctx, s.d().DB, rec.SessionID,
		int64(rec.PromptTokens), int64(rec.CompletionTokens), cost); err != nil {
		s.logf("会话用量累加失败: session=%s err=%v", rec.SessionID, err)
	}
	// 单轮预算记账（2026-12-04）：即使落账失败也照样计预算——预算防的是「这一轮还要
	// 再烧多少」，不依赖汇总列是否写成功。
	s.chargeTurnTokens(rec.SessionID, int64(rec.PromptTokens+rec.CompletionTokens))
	s.Publisher().Pub(rec.SessionID, rec.CaseID, rec.StepID, eventbus.EventLLMUsage, "info", payload)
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
