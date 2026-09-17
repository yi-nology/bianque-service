package llm

// BreakerModel 主模型熔断装饰器（eino BaseChatModel/ToolCallingChatModel 双形态）。
//
// FailoverModel 只覆盖「单次失败切备」；主模型持续故障（限流/超时抖动）时每个环节
// 仍要先吃满一次主模型失败再切换。本装饰器包在 FailoverModel 的主模型位：连续 trip
// 次失败后开熔断，冷却期内主模型调用立即失败——外层 failover 看到的就是主模型秒败，
// 直接切备，故障期延迟与配额消耗回归常量。冷却期满放行单个半开探测（agentkit/breaker
// 状态机：closed → open → half-open → closed/reopen），成功闭合、失败重开。
//
// 判定边界：调用方语义的失败不计数——ctx 已取消/超时时的错误不记 Failure（与
// FailoverModel「调用方取消不切换」同一语义，避免把用户取消/环节超时算到模型头上）。
// WithTools 派生实例共享同一熔断状态（每轮 ReAct 都会重新派生带工具的模型，状态必须
// 跨派生累积）。

import (
	"context"
	"fmt"
	"sync"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/agentkit/breaker"
)

// OnModelBreakerOpen 模型熔断打开观测钩子（main 装配到日志+metrics；nil=静默）。
var OnModelBreakerOpen func(modelName, lastErr string)

// breakerState 跨派生共享的熔断状态（Breaker 自身并发安全；OnOpen 的
// wasOpen/openedNow 判定对由本锁串行化——并行子步下避免熔断打开事件双发）。
type breakerState struct {
	mu  sync.Mutex
	br  *breaker.Breaker
	now func() time.Time // 测试注入时钟；nil = time.Now
}

func (s *breakerState) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// record 记一次结果并返回「本次是否由闭合转打开」。
func (s *breakerState) record(err error, now time.Time) (openedNow bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.br.Success()
		return false
	}
	if s.br == nil {
		return false
	}
	wasOpen := s.br.Opened(now)
	s.br.Failure(now)
	return !wasOpen && s.br.Opened(now)
}

// BreakerModel 熔断装饰模型（构建后只读；OnOpen 构建期设置）。
type BreakerModel struct {
	inner einomodel.BaseChatModel
	name  string
	st    *breakerState
	// OnOpen 熔断由闭合转打开时触发一次（lastErr=触发熔断的最后一次错误；nil=静默）。
	OnOpen func(modelName, lastErr string)
}

var _ einomodel.ToolCallingChatModel = (*BreakerModel)(nil)

// NewBreakerModel 熔断装饰。trip=连续失败阈值，cooldown=冷却期（<=0 走 agentkit 缺省）。
func NewBreakerModel(inner einomodel.BaseChatModel, name string, trip int, cooldown time.Duration) *BreakerModel {
	return &BreakerModel{inner: inner, name: name, st: &breakerState{br: breaker.New(trip, cooldown)}}
}

// WithTools 工具绑定转发：派生实例共享同一熔断状态（不可变派生，eino 契约同 FailoverModel）。
func (m *BreakerModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	iw, ok := m.inner.(einomodel.ToolCallingChatModel)
	if !ok {
		return nil, fmt.Errorf("llm: breaker 内层模型 %s 不支持工具绑定（ToolCallingChatModel）", m.name)
	}
	w, err := iw.WithTools(tools)
	if err != nil {
		return nil, fmt.Errorf("llm: breaker 内层模型 %s 绑定工具失败: %w", m.name, err)
	}
	return &BreakerModel{inner: w, name: m.name, st: m.st, OnOpen: m.OnOpen}, nil
}

// Generate 熔断中直接失败（外层 failover 据此切备）；放行则透传并记录成败。
func (m *BreakerModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	now := m.st.clock()
	if !m.st.br.Allow(now) {
		return nil, fmt.Errorf("llm: 模型 %s 熔断中（冷却期内跳过，直接降级）", m.name)
	}
	resp, err := m.inner.Generate(ctx, input, opts...)
	m.record(ctx, err, now)
	return resp, err
}

// Stream 与 Generate 同一熔断语义（首块前失败才可判定；已在流中失败无法计数重放）。
func (m *BreakerModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	now := m.st.clock()
	if !m.st.br.Allow(now) {
		return nil, fmt.Errorf("llm: 模型 %s 熔断中（冷却期内跳过，直接降级）", m.name)
	}
	sr, err := m.inner.Stream(ctx, input, opts...)
	m.record(ctx, err, now)
	return sr, err
}

func (m *BreakerModel) record(ctx context.Context, err error, now time.Time) {
	if err == nil {
		m.st.record(nil, now)
		return
	}
	if ctx.Err() != nil {
		return // 调用方取消/超时：不计入模型连续失败
	}
	if m.st.record(err, now) && m.OnOpen != nil {
		m.OnOpen(m.name, err.Error())
	}
}
