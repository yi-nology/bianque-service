package scheduler

import (
	"context"
	"time"

	akllm "git.enjoye.top/enjoydream/agentkit/llm"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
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
	cost := s.priceOf(rec.Model, rec.PromptTokens, rec.CompletionTokens)
	if cost > 0 {
		payload["cost_usd"] = cost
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
	s.pub(rec.SessionID, rec.CaseID, rec.StepID, eventbus.EventLLMUsage, "info", payload)
}

// priceOf 按模型名匹配定价表估算单次调用成本（USD；未配价返回 0，不阻塞记账）。
// 匹配语义（精确→最长前缀回落）已下沉 agentkit/llm.PriceOf（v0.9.5）；此处只做 conf 类型转换。
func (s *Scheduler) priceOf(model string, prompt, completion int) float64 {
	pricing := make(map[string]akllm.Price, len(s.d().Pricing))
	for name, p := range s.d().Pricing {
		pricing[name] = akllm.Price{InputPerM: p.InputPerM, OutputPerM: p.OutputPerM}
	}
	return akllm.PriceOf(pricing, model, prompt, completion)
}
