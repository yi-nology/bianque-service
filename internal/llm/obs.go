// obs.go — LLM 用量采集（DeepSeek harness 式可观测的数据地基）：
// eino callbacks.Handler 在每次 ChatModel 调用结束时拿到完整 Message + TokenUsage
// （含 CachedTokens/ReasoningTokens/FinishReason——obsx.OnUsage 五数字回调拿不到的都在这），
// 归因（session/step/agent）由编排链路经 ctx 注入，无归因的调用静默跳过（mock/admin 路径零影响）。
// 不改 agentkit：eino callbacks 是公开扩展点，两条调用路径（llm.Client 与 ReAct RawModel 旁路）都拦截得到。
package llm

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/model"
)

// Attribution 用量归因（ctx 携带，随编排链路下沉到 eino Generate）。
type Attribution struct {
	SessionID string
	CaseID    string
	StepID    *uint64 // nil = 环节外调用（意图路由等）：事件仍归会话，不挂环节
	Agent     string  // agent slug；环节外调用可留空
}

type attributionKey struct{}

// WithAttribution ctx 注入归因；不注入 = 不产 llm_usage 事件。
func WithAttribution(ctx context.Context, a Attribution) context.Context {
	return context.WithValue(ctx, attributionKey{}, a)
}

func attributionFrom(ctx context.Context) (Attribution, bool) {
	a, ok := ctx.Value(attributionKey{}).(Attribution)
	return a, ok
}

// callCounter 单环节 LLM 调用轮次计数（可变结构挂 ctx；重试与 ReAct 多轮共用，原子递增）。
type callCounter struct{ n atomic.Int64 }

type counterKey struct{}

// WithCallCounter ctx 挂轮次计数器（每个 agent 运行作用域一个，iteration 由此而来）。
func WithCallCounter(ctx context.Context) context.Context {
	return context.WithValue(ctx, counterKey{}, &callCounter{})
}

// UsageRecord 单次 LLM 调用的用量记录（llm_usage 事件的 payload 源）。
type UsageRecord struct {
	SessionID        string
	CaseID           string
	StepID           *uint64
	Agent            string
	Model            string // 实际执行的模型标识（eino RunInfo.Type）
	PromptTokens     int
	CachedTokens     int
	CompletionTokens int
	ReasoningTokens  int
	TotalTokens      int
	DurationMS       int64
	FinishReason     string
	Iteration        int64 // 本环节第几次 LLM 调用（1 起；无计数器作用域为 0）
}

// Sink 用量出口（main 装配为 scheduler.PublishUsage：发 llm_usage 事件 + 会话汇总列累加）。
type Sink func(UsageRecord)

type startKey struct{}

// NewUsageHandler 构建 eino callbacks.Handler（非流式 OnStart/OnEnd 两时机；本项目全链非流式）。
func NewUsageHandler(onRecord Sink) callbacks.Handler {
	return callbacks.NewHandlerBuilder().
		OnStartFn(func(ctx context.Context, _ *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
			return context.WithValue(ctx, startKey{}, time.Now())
		}).
		OnEndFn(func(ctx context.Context, info *callbacks.RunInfo, output callbacks.CallbackOutput) context.Context {
			out := model.ConvCallbackOutput(output)
			if out == nil || out.TokenUsage == nil {
				return ctx // mock/无用量：不产事件
			}
			att, ok := attributionFrom(ctx)
			if !ok || att.SessionID == "" {
				return ctx // 无归因（admin 探测等）：静默跳过
			}
			rec := UsageRecord{
				SessionID:        att.SessionID,
				CaseID:           att.CaseID,
				StepID:           att.StepID,
				Agent:            att.Agent,
				Model:            modelOf(info),
				PromptTokens:     out.TokenUsage.PromptTokens,
				CachedTokens:     out.TokenUsage.PromptTokenDetails.CachedTokens,
				CompletionTokens: out.TokenUsage.CompletionTokens,
				ReasoningTokens:  out.TokenUsage.CompletionTokensDetails.ReasoningTokens,
				TotalTokens:      out.TokenUsage.TotalTokens,
			}
			if start, ok := ctx.Value(startKey{}).(time.Time); ok && !start.IsZero() {
				rec.DurationMS = time.Since(start).Milliseconds()
			}
			if c, ok := ctx.Value(counterKey{}).(*callCounter); ok {
				rec.Iteration = c.n.Add(1)
			}
			if out.Message != nil && out.Message.ResponseMeta != nil {
				rec.FinishReason = out.Message.ResponseMeta.FinishReason
			}
			if onRecord != nil {
				onRecord(rec)
			}
			return ctx
		}).
		Build()
}

// modelOf 实际执行模型标识（RunInfo.Type）。
func modelOf(info *callbacks.RunInfo) string {
	if info == nil {
		return ""
	}
	return info.Type
}
