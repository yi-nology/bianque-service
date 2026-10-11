package llm

// RetryModel 429 退避重试装饰模型（批次二百二十九，e2e --real 限流毒跑在案）：
// 配额型供应商（token plan）在突发下返回 429/Throttling——此前一次失败即硬错
// （会话未收敛级联，552 次 429 实证）。本装饰对 429 形态错误做指数退避重试
// （2s/4s/8s/16s/32s 共 5 次，±25% 抖动；ctx 取消即停），其余错误原样透传
// （breaker/failover 语义不变）。抖动是并行扇出刚需：故障链多专家同拍撞
// BurstRate 时，无抖动的等比退避会整队同步重撞（实弹 2026-10-10 Docker 被测体
// 三轮 429 灭三专家，14s 退避窗不够阿里突发限流恢复）。
// 包装位=并发治理（GovernorModel）之外：退避等待不占在飞令牌，重试重入时重新排队。
// 429 判定=错误串含 "429"（agentkit 把 HTTP 状态包进错误串，无结构化码可用）——
// 误伤面=错误消息恰好含 "429" 字串的非限流错误会多等几轮重试，语义无害。

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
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

func isThrottled(err error) bool {
	return err != nil && strings.Contains(err.Error(), "429")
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
