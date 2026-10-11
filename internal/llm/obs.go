// obs.go — LLM 用量采集（DeepSeek harness 式可观测的数据地基）：
// eino callbacks.Handler 在每次 ChatModel 调用结束时拿到完整 Message + TokenUsage
// （含 CachedTokens/ReasoningTokens/FinishReason——obsx v0.10.12 前的五数字 OnUsage
// 回调拿不到的都在这，现为本仓记账唯一出口），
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
	Model     string  // 实际模型名（ModelRouter.ModelName，与选链同源）；定价与展示用
}

type attributionKey struct{}

// WithAttribution ctx 注入归因；不注入 = 不产 llm_usage 事件。
func WithAttribution(ctx context.Context, a Attribution) context.Context {
	return context.WithValue(ctx, attributionKey{}, a)
}

// WithAttributionModel 覆写已注入归因的模型名（runner P2-4：思考档位解析在 assemble 后
// 才能定链——先注入归因骨架，选链完成回填模型名，调用与账本恒同源）。未注入归因时为
// no-op（环节外调用不受影响）。
func WithAttributionModel(ctx context.Context, model string) context.Context {
	if a, ok := attributionFrom(ctx); ok {
		a.Model = model
		return context.WithValue(ctx, attributionKey{}, a)
	}
	return ctx
}

// AttributionFrom 读回 ctx 归因（runner 流式用量面 OnUsage 闭包取值用；未注入 ok=false）。
func AttributionFrom(ctx context.Context) (Attribution, bool) {
	return attributionFrom(ctx)
}

func attributionFrom(ctx context.Context) (Attribution, bool) {
	a, ok := ctx.Value(attributionKey{}).(Attribution)
	return a, ok
}

// callCounter 单环节 LLM 调用轮次计数（可变结构挂 ctx；重试与 ReAct 多轮共用，原子递增）。
type callCounter struct{ n atomic.Int64 }

type counterKey struct{}

// WithCallCounter ctx 挂轮次计数器（每个 agent 运行作用域一个，iteration 由此而来）。
// OnRetryAttempt LLM 调用级重试留痕钩子（批三百零七，挂账清偿轮；attempt_retried
// 事件此前只覆盖协议级重试——429 退避在 RetryModel 内静默，排障把两段近似重复输出
// 误读为模型重复劳动）：每次退避等待结束真要重试时回调（attempt=物理尝试序号 ≥2、
// lastErr=上一次失败、归因从 ctx AttributionFrom 读，旁路无归因=零值交调用侧判）。
// nil=不回调。**挂账定位勘误**：调用级重试实现在本包 RetryModel（挂账原记「实现在
// agentkit 侧」——agentkit llm.Client.generateRetry 在 bianque 运行栈从未被构造，
// 真实重试面是本包 429 退避装饰），随本仓发版不随 agentkit 节奏。
var OnRetryAttempt func(a Attribution, attempt int, lastErr error)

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
			// 已有起点（adk/compose 嵌套包装会二次触发 OnStart）不覆盖：保留最外层起点，
			// 保证每次真实调用的耗时从调用进入算起。
			if _, ok := ctx.Value(startKey{}).(time.Time); ok {
				return ctx
			}
			return context.WithValue(ctx, startKey{}, time.Now())
		}).
		OnEndFn(func(ctx context.Context, info *callbacks.RunInfo, output callbacks.CallbackOutput) context.Context {
			// 同一次调用会冒出两次 OnEnd：带 RunInfo 的（graph/compose 节点）与不带 RunInfo 的
			// 杂散包装层回调。只认带 RunInfo 的，否则 token 双计、iteration 虚增（mock 冒烟实测）。
			if info == nil || info.Type == "" {
				return ctx
			}
			out := model.ConvCallbackOutput(output)
			if out == nil {
				return ctx
			}
			usage := out.TokenUsage
			if usage == nil && out.Message != nil && out.Message.ResponseMeta != nil {
				// compose 图节点对裸 ChatModel 只透传 Message（组件自身不构造 CallbackOutput）——
				// 从 ResponseMeta.Usage 兜底（mock 桩 / 自实现模型走这条路）。
				if u := out.Message.ResponseMeta.Usage; u != nil {
					usage = &model.TokenUsage{
						PromptTokens:            u.PromptTokens,
						PromptTokenDetails:      model.PromptTokenDetails{CachedTokens: u.PromptTokenDetails.CachedTokens},
						CompletionTokens:        u.CompletionTokens,
						TotalTokens:             u.TotalTokens,
						CompletionTokensDetails: model.CompletionTokensDetails{ReasoningTokens: u.CompletionTokensDetails.ReasoningTokens},
					}
				}
			}
			if usage == nil {
				return ctx // 无用量：不产事件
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
				Model:            att.Model,
				PromptTokens:     usage.PromptTokens,
				CachedTokens:     usage.PromptTokenDetails.CachedTokens,
				CompletionTokens: usage.CompletionTokens,
				ReasoningTokens:  usage.CompletionTokensDetails.ReasoningTokens,
				TotalTokens:      usage.TotalTokens,
			}
			if rec.Model == "" {
				rec.Model = modelOf(info) // 归因未带模型名（如旁路调用）时退回组件类型标识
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
