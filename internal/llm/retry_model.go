package llm

// RetryModel 429 退避重试装饰模型（批次二百二十九，e2e --real 限流毒跑在案）：
// 配额型供应商（token plan）在突发下返回 429/Throttling——此前一次失败即硬错
// （会话未收敛级联，552 次 429 实证）。本装饰对 429 形态错误做指数退避重试
// （2s/4s/8s/16s/32s 共 5 次，±25% 抖动；ctx 取消即停），其余错误原样透传
// （breaker/failover 语义不变）。抖动是并行扇出刚需：故障链多专家同拍撞
// BurstRate 时，无抖动的等比退避会整队同步重撞（实弹 2026-10-10 Docker 被测体
// 三轮 429 灭三专家，14s 退避窗不够阿里突发限流恢复）。
// 包装位=并发治理（GovernorModel）之外：退避等待不占在飞令牌，重试重入时重新排队。
// 429 判定=错误串的**限流形态**（状态码邻接 HTTP 上下文词，或命中 rate_limit 词族；
// agentkit 把 HTTP 状态包进错误串，无结构化码可用）。此前用裸 Contains("429") 并把
// 误伤判为「语义无害」——不无害，退避 2+4+8+16+32≈62s 串行，误判一次卡满一分钟；
// 已收紧（见 throttleRe）。

import (
	"context"
	"fmt"
	"math/rand/v2"
	"regexp"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// 限流重试参数（全链通用常量；429 重试对生产同样是无害自愈，不做配置面）。
const (
	retryMaxRetries = 5
	retryBaseDelay  = 2 * time.Second
)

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
		return nil, fmt.Errorf("llm: retry 内层模型 %s 不支持工具绑定（ToolCallingChatModel）", m.name)
	}
	w, err := iw.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &RetryModel{inner: w, name: m.name}, nil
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

func isThrottled(err error) bool {
	return err != nil && throttleRe.MatchString(err.Error())
}

// Stream 透传（扁鹊全链非流式；流式限流重试待流式真正启用时再做——流中途失败的重试
// 语义=已消费分片作废，不能套用 Generate 的整调重试）。
func (m *RetryModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return m.inner.Stream(ctx, input, opts...)
}

// Generate 限流退避透传。
func (m *RetryModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	var lastErr error
	for attempt := 0; attempt <= m.maxRetries; attempt++ {
		if attempt > 0 {
			delay := m.baseDelay << (attempt - 1) // 2s/4s/8s/16s/32s
			// ±25% 抖动：并行扇出的多分支退避不同拍，重入不再整队同步重撞。
			if jitter := delay / 4; jitter > 0 {
				delay += time.Duration(rand.Int64N(int64(jitter)*2+1)) - jitter
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
			// 重试留痕（批三百零七）：退避等待已结束、重试调用即将发生——留痕「确实
			// 重试了」而非「决定重试」（等待期 ctx 取消时不谎报）。归因零值=旁路调用，
			// 交接线侧静默。
			if OnRetryAttempt != nil {
				a, _ := AttributionFrom(ctx)
				OnRetryAttempt(a, attempt+1, lastErr)
			}
		}
		msg, err := m.inner.Generate(ctx, input, opts...)
		if !isThrottled(err) {
			return msg, err
		}
		lastErr = err
	}
	return nil, fmt.Errorf("llm: %s 限流重试耗尽（%d 次）: %w", m.name, m.maxRetries, lastErr)
}
