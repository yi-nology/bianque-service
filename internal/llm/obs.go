// obs.go — LLM 用量采集：**采集机制委派 oagentkit/llm，本仓只留「归因语义」**。
//
// # 为什么要委派
//
// 采集机制（eino callbacks 时机、usage 提取、耗时/轮次计数、防重）曾在本仓
// 自造一份（130 行），与 oagentkit/llm 的 usage.go 逐条同形（同款 OnStart 起点
// 不覆盖、同款「只认带 RunInfo 的 OnEnd」、同款 ResponseMeta.Usage 兜底），
// 但**少了两样上游有的东西**：
//
//   - **流式分支**（OnEndWithStreamOutput）：本仓当时全链非流式，一旦开流，
//     只注册 OnEnd 的 handler **一条记录都不产生**（静默失明）；
//   - **Client 已记账防重标记**：Client 侧配了 OnUsage 时，callbacks 侧自动跳过，
//     两侧不会双计。
//
// 故采集机制整个交给上游；本仓保留的是**领域语义**（归因字段、模型名口径、
// 落库事件的类型），那是本仓自己的账本口径，不该由框架决定。
//
// # 归因怎么过桥
//
// 上游的归因通道是 Labels（map[string]string，**注入时拷贝**），
// 本仓的归因是**带类型**的结构（StepID 是 *uint64）。故本仓在注入归因时
// 同步注入上游标签，回调侧再解回带类型结构——标签键由本仓定义（领域键）。
//
// 归因里的 **Model 是实际模型名**（ModelRouter.ModelName，与选链同源），
// 用于定价与展示；上游 UsageRecord.Model 是 eino RunInfo.Type（组件类型标识）。
// 两者口径不同，故 Model 以本仓归因为准，缺省才回退上游口径——
// 定价按组件类型标识算会**恒算不出价**（所有模型同价 = 定价失效）。
package llm

import (
	"context"
	"strconv"

	"github.com/cloudwego/eino/callbacks"
	akllm "github.com/oagentkit/llm"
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

// 归因标签键（上游 Labels 通道的键名；领域键由本仓定义）。
const (
	labelSessionID = "session_id"
	labelCaseID    = "case_id"
	labelStepID    = "step_id"
	labelAgent     = "agent"
	labelModel     = "model"
)

// WithAttribution ctx 注入归因；不注入 = 不产 llm_usage 事件。
//
// 同时注入上游标签（采集器从那里读归因）——两处注入保持同一份语义。
func WithAttribution(ctx context.Context, a Attribution) context.Context {
	ctx = context.WithValue(ctx, attributionKey{}, a)
	return akllm.WithUsageLabels(ctx, attributionLabels(a))
}

// WithAttributionModel 覆写已注入归因的模型名（runner P2-4：思考档位解析在 assemble 后
// 才能定链——先注入归因骨架，选链完成回填模型名，调用与账本恒同源）。未注入归因时为
// no-op（环节外调用不受影响）。
func WithAttributionModel(ctx context.Context, model string) context.Context {
	if a, ok := attributionFrom(ctx); ok {
		a.Model = model
		ctx = context.WithValue(ctx, attributionKey{}, a)
		// 上游标签是**注入时的拷贝**，故模型回填必须重新注入一次——
		// 否则采集侧读到回填前的空模型名，定价回退到组件类型标识（恒算不出价）。
		ctx = akllm.WithUsageLabels(ctx, attributionLabels(a))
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

// attributionLabels 把带类型的归因摊成上游标签。
func attributionLabels(a Attribution) map[string]string {
	labels := map[string]string{
		labelSessionID: a.SessionID,
		labelCaseID:    a.CaseID,
		labelAgent:     a.Agent,
		labelModel:     a.Model,
	}
	if a.StepID != nil {
		labels[labelStepID] = strconv.FormatUint(*a.StepID, 10)
	}
	return labels
}

// WithCallbacksUsage / CallbacksUsageActive —— 「eino callbacks 用量单源在场」的 ctx 标记。
//
// 组合根 setupObservability 注册 llm.NewUsageHandler(usageSink) 作 eino callbacks 时打标。
// 消费方：runner 的 loop 事件映射器——agentloop 的 usage 增量片段与 callbacks 的
// UsageRecord 是同一笔物理调用的两份投影，两者都喂 usageSink 即双计（2026-12-21 43
// 实弹：3 次调用 6 条 llm_usage，session 汇总列 prompt_tokens=120386=2×60193、
// turn_token_budget 同被翻倍）。见标 ⇒ 映射器不再发 usage（callbacks 记录字段更全：
// cached/reasoning/duration/finish_reason）；无标（直构单测/极简装配）仍走映射器兜底。
type callbacksUsageKey struct{}

func WithCallbacksUsage(ctx context.Context) context.Context {
	return context.WithValue(ctx, callbacksUsageKey{}, true)
}

func CallbacksUsageActive(ctx context.Context) bool {
	v, _ := ctx.Value(callbacksUsageKey{}).(bool)
	return v
}

// WithCallCounter ctx 挂轮次计数器（每个 agent 运行作用域一个，iteration 由此而来）。
func WithCallCounter(ctx context.Context) context.Context {
	return akllm.WithCallCounter(ctx)
}

// OnRetryAttempt LLM 调用级重试留痕钩子（批三百零七，挂账清偿轮；attempt_retried
// 事件此前只覆盖协议级重试——429 退避在 RetryModel 内静默，排障把两段近似重复输出
// 误读为模型重复劳动）：每次退避等待结束真要重试时回调（attempt=物理尝试序号 ≥2、
// lastErr=上一次失败、归因从 ctx AttributionFrom 读，旁路无归因=零值交调用侧判）。
// nil=不回调。**挂账定位勘误**：调用级重试实现在本包 RetryModel（挂账原记「实现在
// agentkit 侧」——agentkit llm.Client.generateRetry 在 bianque 运行栈从未被构造，
// 真实重试面是本包 429 退避装饰），随本仓发版不随 agentkit 节奏。
var OnRetryAttempt func(a Attribution, attempt int, lastErr error)

// OnLLMRetryExhausted LLM **限流重试耗尽**钩子（2026-10-22 生产实弹补）。
//
// # 为什么要有这个钩子
//
// 生产实弹（2026-10-22）：LLM 凭证失效 ⇒ 每个调用都 429 ⇒ 退避重试 5 次耗尽 ⇒
// 「域 agent 失败/未确认」的兜底占位报告 ⇒ 轮次仍以 succeeded 收口。整场故障在
// 事件面（只有 attempt_retried 与报告正文）、指标面（llm_calls 一次都没成功 ⇒ 计数不出现）、
// 告警面（无 Prometheus 抓取）**三处都看不见**——只有「某次会话的每个域都降级」这种
// 间接信号。
//
// 而「重试耗尽」正是失败**定型**的那个点：此前的 attempt_retried 只是「还要再试」
// （可能是瞬时限流），耗尽才是「这次没成」⇒ 它的计数是唯一能直接表达
// 「LLM 不可用」的信号。
var OnLLMRetryExhausted func(model string, attempts int)

// UsageRecord 单次 LLM 调用的用量记录（llm_usage 事件的 payload 源）。
//
// 保持本仓自有的**带类型**结构：落库侧（scheduler.PublishUsage）按字段取
// session/case/step/agent 与模型名，泛化成 map 会把类型化保证丢掉。
type UsageRecord struct {
	SessionID        string
	CaseID           string
	StepID           *uint64
	Agent            string
	Model            string // 实际执行的模型标识（归因注入的实际模型名）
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

// NewUsageHandler 构建 eino callbacks.Handler。
//
// 采集机制（时机、流式分支、usage 提取、耗时/轮次、防重）全部在上游
// oagentkit/llm；本包只做**归因语义翻译**：上游记录 → 本仓带类型的 UsageRecord。
//
// 无归因（session 为空：admin 探测等）静默跳过——与旧实现同语义。
func NewUsageHandler(onRecord Sink) callbacks.Handler {
	return akllm.NewUsageHandler(func(r akllm.UsageRecord) {
		if onRecord == nil {
			return
		}
		rec := UsageRecord{
			SessionID:        r.Labels[labelSessionID],
			CaseID:           r.Labels[labelCaseID],
			Agent:            r.Labels[labelAgent],
			Model:            r.Labels[labelModel],
			PromptTokens:     r.PromptTokens,
			CachedTokens:     r.CachedTokens,
			CompletionTokens: r.CompletionTokens,
			ReasoningTokens:  r.ReasoningTokens,
			TotalTokens:      r.TotalTokens,
			DurationMS:       r.DurationMS,
			FinishReason:     r.FinishReason,
			Iteration:        r.Iteration,
		}
		// 归因未带模型名（如旁路调用）时退回组件类型标识（上游口径）。
		if rec.Model == "" {
			rec.Model = r.Model
		}
		// 无归因（admin 探测等）：静默跳过，不产事件。
		if rec.SessionID == "" {
			return
		}
		if s := r.Labels[labelStepID]; s != "" {
			if v, err := strconv.ParseUint(s, 10, 64); err == nil {
				rec.StepID = &v
			}
		}
		onRecord(rec)
	})
}
