package llm

// RetryModel 429 退避重试装饰模型（批次二百二十九，e2e --real 限流毒跑在案）：
// 配额型供应商（token plan）在突发下返回 429/Throttling——此前一次失败即硬错
// （会话未收敛级联，552 次 429 实证）。本装饰对 429 形态错误做指数退避重试
// （2s/4s/8s/16s/32s 共 5 次，抖动；ctx 取消即停），其余错误原样透传
// （breaker/failover 语义不变）。抖动是并行扇出刚需：故障链多专家同拍撞
// BurstRate 时，无抖动的等比退避会整队同步重撞（实弹 2026-10-10 Docker 被测体
// 三轮 429 灭三专家，14s 退避窗不够阿里突发限流恢复）。
// 包装位=并发治理（GovernorModel）之外：退避等待不占在飞令牌，重试重入时重新排队。
//
// # 退避机制委派 oekit/concurrency/retry
//
// 退避+抖动的算法此前在本文件自造（#48 的根因：同一个仓里两份实现，早晚会漏）。
// 现交给 retry.DoValue：指数退避/抖动/封顶/ctx 取消只有一份实现。
// 本文件保留的是**领域判断**（429 形态判定 = 限流重试的唯一闸门）——
// 那是本仓的账本口径（重试耗尽要留痕、错误文案要对运维可读），不该由框架决定。
//
// 语义差异（如实记录）：本仓原抖动是**双侧 ±25%**，上游是**单侧向上**
// （[d, d*(1+ratio))，不打散到比计算值更短）——上游语义更稳（退避不会短于
// 承诺值），打散效果等价。其余（2s/4s/8s/16s/32s 序列、ctx 取消即停、
// 非限流错误原样透传、耗尽文案）保持不变。
//
// 429 判定=错误串的**限流形态**（状态码邻接 HTTP 上下文词，或命中 rate_limit 词族；
// agentkit 把 HTTP 状态包进错误串，无结构化码可用）。此前用裸 Contains("429") 并把
// 误伤判为「语义无害」——不无害，退避 2+4+8+16+32≈62s 串行，误判一次卡满一分钟；
// 已收紧（见 throttleRe）。

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/oekit/concurrency/retry"
	retryhttpx "github.com/oekit/concurrency/retry/httpx"
)

// 限流重试参数（全链通用常量；429 重试对生产同样是无害自愈，不做配置面）。
const (
	retryMaxRetries = 5
	retryBaseDelay  = 2 * time.Second
)

// retryJitterRatio 抖动比例（上游 retry 的比例抖动：单侧向上 [d, d*(1+ratio))）。
const retryJitterRatio = 0.25

type RetryModel struct {
	inner      einomodel.BaseChatModel
	name       string
	maxRetries int           // 测试可调短（行为验证用短基准，不测真实时长）
	baseDelay  time.Duration // 首轮退避基准，按轮次左移（2s/4s/8s）
}

var _ einomodel.ToolCallingChatModel = (*RetryModel)(nil)

// NewRetryModel 限流退避装饰（包在 GovernorModel/failover/breaker 最外层）。
func NewRetryModel(inner einomodel.BaseChatModel, name string) *RetryModel {
	return &RetryModel{inner: inner, name: name, maxRetries: retryMaxRetries, baseDelay: retryBaseDelay}
}

// WithTools 工具绑定转发：派生实例沿用同一重试配置（eino 契约同 Breaker/Governor）。
func (m *RetryModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	iw, ok := m.inner.(einomodel.ToolCallingChatModel)
	if !ok {
		return nil, ekiterrors.Newf("llm: retry 内层模型 %s 不支持工具绑定（ToolCallingChatModel）", m.name)
	}
	w, err := iw.WithTools(tools)
	if err != nil {
		return nil, err
	}
	// 派生必须原样沿用重试配置：丢 maxRetries/baseDelay 会退化成零值
	// （首次 429 即「耗尽（0 次）」——工具路径全灭退避，2026-11-24 43 实弹
	// 诊断会话带工具轮 429 一击致命、纯问答轮正常即此分叉）。
	return &RetryModel{inner: w, name: m.name, maxRetries: m.maxRetries, baseDelay: m.baseDelay}, nil
}

// throttleRe 限流形态判据：\b429\b，或**无空格的** rate[_-]?limit 错误码形态。
//
// 词边界就是第一条的全部关键：它拒掉真实高频的误伤源（"prompt: 1429 tokens"、
// "embedding length 4290"、"4290 条记录"），因为那里的 429 是更长数字的一部分。
//
// **不要再叠加任何额外限制**，三类都踩过（详见 AGENTS.md 同名段）：
//  1. 「必须邻接 http/status/code 上下文词」——收紧初版加了，结果裸 "429"
//     （批次二百二十九 552 次生产实弹的限流形态）与 "429 Throttling" 全漏判，
//     被既有 TestRetryModelOnRetryAttempt 打红。那是假精度、真漏判。
//  2. 「另加 \bthrottl 词族」——纯属推测性（没有任何真实形态依赖它），净效果是把
//     误判源从「数字」换成「单词」：runner 会把工具输出片段（%.600s）与模型自由
//     文本拼进错误消息，"please throttle the connection" 这类散文即命中，而误判
//     代价正是本批要消灭的 ≈62s 串行卡死。已删。
//  3. rate_limit **必须无空格**：[_-]? 是分隔符位而非 \s——于是 "rate_limit_error"、
//     "RateLimitError"（OpenAI 等的真实错误码形态）命中，而散文 "rate limit your
//     requests" 不命中。ops 采集工具确实可能查出带 rate limit 字样的接口配额信息，
//     那种情况下退避 62s 是纯浪费。
//
// 此前是裸 strings.Contains(err.Error(), "429")，且头注释把误伤判为「语义无害」——
// 实测不无害：退避是 2+4+8+16+32≈62s 串行等待，一次误判就让整个会话卡住一分钟。
var throttleRe = regexp.MustCompile(`(?i)(?:\b429\b|\brate[_-]?limit)`)

// 结构化 HTTP 状态码通道（oagentkit/llm#210 起的 provider 契约，批次五百八十二吃
// 该红利）：错误链上实现 HTTPStatusCode() int（兼容更老的 StatusCode() int）即进入
// 结构化通道——状态码是生产端事实，文本只是它的投影。上游 ClassifyLLMError 同款
// 取值序（其 httpStatus 未导出，故这里按同一契约自行断言；两处都只做「取值」）。
type httpStatusCoder interface{ HTTPStatusCode() int }

type statusCodeProvider interface{ StatusCode() int }

// isThrottled 限流判定：**结构化状态码优先采信，文本兜底照旧**。
//
// 两个通道是**并集**不是替换：状态码 429 直接命中（即使错误串里没有任何限流词），
// 否则落回文本正则。刻意不做「状态码非 429 就否决文本」——误判方向决定代价
// （AGENTS.md）：判成「瞬态」只是白等退避，判成「永久」= 直接放弃自愈，所以新增
// 通道只许加覆盖、不许收窄既有判定。
//
// 为什么保留文本兜底：本仓错误链里仍有大量没有类型的历史形态（网关拼句、工具输出
// 片段被 `%.600s` 拼进错误消息），且 go-openai 的 *RequestError 用字段而非方法。
// 文本兜底**只有一条正则**（裸 429 词边界 + 无空格的 rate_limit 词族）——三条
// 收紧教训见 AGENTS.md：不要再叠加任何上下文词限制（假精度、真漏判），也不要引入
// throttl 散文词族（把误判源从数字换成单词，代价仍是 ≈62s 串行卡死）。
func isThrottled(err error) bool {
	if err == nil {
		return false
	}
	if structuredHTTPStatus(err) == 429 {
		return true
	}
	return throttleRe.MatchString(err.Error())
}

// structuredHTTPStatus 取错误链上的结构化 HTTP 状态码（0=无类型信息）。
// 判定序与上游 llm.ClassifyLLMError 一致：HTTPStatusCode() → StatusCode()。
func structuredHTTPStatus(err error) int {
	var sc httpStatusCoder
	if errors.As(err, &sc) {
		return sc.HTTPStatusCode()
	}
	var sp statusCodeProvider
	if errors.As(err, &sp) {
		return sp.StatusCode()
	}
	return 0
}

// throttleExhausted 限流退避耗尽的错误包装。
//
// **自报可重试**：实现 `Retryable() bool`（toolfail 的 RetryableReporter 契约，
// 鸭子类型——本包不需要 import 任何分类包）。于是下游（链节点的节点级重试）能
// 按**类型**判瞬态（toolfail.Classify 走 errors.As 链捡自报），而不是去匹配错误
// 文本——AGENTS.md 的纪律：出现新的错误文本判定点时先问「生产者能不能给类型」。
//
// 错误文案**逐字不变**（Error() 原样返回底层错误）——运维读到的还是
// 「llm: <模型> 限流重试耗尽（N 次）: <原始错误>」，只是多了一条类型通道。
type throttleExhausted struct{ err error }

func (e *throttleExhausted) Error() string { return e.err.Error() }

// Unwrap 保留底层错误链（errors.Is/As 仍能穿透到原始错误）。
func (e *throttleExhausted) Unwrap() error { return e.err }

// Retryable 自报：限流退避耗尽是瞬态形态的失败，原样重试有意义。
func (e *throttleExhausted) Retryable() bool { return true }

// Stream 透传（扁鹊全链非流式；流式限流重试待流式真正启用时再做——流中途失败的重试
// 语义=已消费分片作废，不能套用 Generate 的整调重试）。
func (m *RetryModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return m.inner.Stream(ctx, input, opts...)
}

// retryConfig 退避参数（委派上游 retry 的单一实现）。DelayHint 接 oekit retry/httpx
// 的 Retry-After 提取（批739c 白捡红利：网关回 Retry-After 时按服务端建议退避，
// 仍受 MaxDelay 封顶——网关侧调节信号优先于本地猜测）。
func (m *RetryModel) retryConfig() retry.Config {
	return retry.Config{
		Attempts:    m.maxRetries + 1, // 总尝试次数（含首次）：5 次重试 = 6 次尝试
		Delay:       m.baseDelay,
		Exponential: true, // Delay*2^(n-1)：2s/4s/8s/16s/32s
		JitterRatio: retryJitterRatio,
		DelayHint:   retryhttpx.RetryAfterHint(),
		// 只有限流形态才重试；其余错误原样透传（与旧实现同语义）。
		Retryable: isThrottled,
	}
}

// Generate 限流退避透传。
func (m *RetryModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	var lastErr error
	msg, err := retry.DoValue(ctx, m.retryConfig(), func(attempt int) (*schema.Message, error) {
		// 重试留痕（批三百零七）：上游的退避等待已在上一次尝试后结束，
		// 此刻正是「重试调用即将发生」——留痕「确实重试了」而非「决定重试」
		// （等待期 ctx 取消时不谎报）。归因零值=旁路调用，交接线侧静默。
		if attempt > 1 && OnRetryAttempt != nil {
			a, _ := AttributionFrom(ctx)
			OnRetryAttempt(a, attempt, lastErr)
		}
		out, gerr := m.inner.Generate(ctx, input, opts...)
		lastErr = gerr
		return out, gerr
	})
	if err != nil && isThrottled(err) {
		// 限流重试耗尽：文案对运维可读（框架只给最后一次错误）。
		// 耗尽 = 失败**定型**（此前的 attempt 只是「还要再试」）⇒ 这里是唯一能直接
		// 表达「LLM 不可用」的点，指标面必须能看见（2026-10-22 生产实弹：整场 LLM
		// 全挂却在事件/指标/告警三处全静默）。
		if OnLLMRetryExhausted != nil {
			OnLLMRetryExhausted(m.name, m.maxRetries+1)
		}
		return nil, fmt.Errorf("llm: %s 限流重试耗尽（%d 次）: %w", m.name, m.maxRetries, &throttleExhausted{err: err})
	}
	return msg, err
}
