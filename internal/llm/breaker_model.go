package llm

// BreakerModel 主模型熔断装饰器（eino BaseChatModel/ToolCallingChatModel 双形态）。
//
// FailoverModel 只覆盖「单次失败切备」；主模型持续故障（限流/超时抖动）时每个环节
// 仍要先吃满一次主模型失败再切换。本装饰器包在 FailoverModel 的主模型位：连续 trip
// 次失败后开熔断，冷却期内主模型调用立即失败——外层 failover 看到的就是主模型秒败，
// 直接切备，故障期延迟与配额消耗回归常量。冷却期满放行半开探测，成功闭合、失败重开。
//
// 熔断内核用 oekit/concurrency/breaker（Google SRE 自适应熔断，代理退役的
// agentkit/breaker 已按 oagentkit llms.txt 归并到此）：closed → open → half-open。
// 该包 API 全量 ctx-aware——Allow(ctx) 在 ctx 已取消时直接返回 ctx.Err() 且不消耗统计，
// 与本装饰器「调用方取消不计入模型失败」的判定边界天然同口径，故走 GenBreaker 代绑定
// 面（AllowGen/FailureGen）消费：陈旧代回报整体作废，探测失联不污染冷却计时。
//
// 判定边界：调用方语义的失败不计数——ctx 已取消/超时时的错误不记 Failure（与
// FailoverModel「调用方取消不切换」同一语义，避免把用户取消/环节超时算到模型头上）。
// WithTools 派生实例共享同一熔断状态（每轮 ReAct 都会重新派生带工具的模型，状态必须
// 跨派生累积）。

import (
	"context"
	"errors"
	"sync"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/oekit/concurrency/breaker"
)

// OnModelBreakerOpen 模型熔断打开观测钩子（main 装配到日志+metrics；nil=静默）。
var OnModelBreakerOpen func(modelName, lastErr string)

// OnModelBreakerTransition 熔断**状态迁移**观测钩子（批次五百八十二，吃
// concurrency 结构化事件 WithBreakerStateChangeEvent 红利，concurrency#351/#376 上游已收）：
// from/to ∈ closed|open|half-open，每次真实迁移恰一次、同步回调、from==to 不触发。
//
// 与 OnModelBreakerOpen 的分工：后者是「闭合→打开」的**业务告警**面（带 lastErr，
// 供日志取证）；本钩子是**全三态**的观测面——半开探测失败重开、探测成功闭合都可见，
// 而这两态此前在本仓不可观测。钩子在熔断内核的**状态机锁内**执行 ⇒ 实现只许做轻量
// 记录（计数/投递），不得反向调用同一个 breaker（死锁）、不得阻塞。
var OnModelBreakerTransition func(modelName, from, to string)

// breakerState 跨派生共享的熔断状态（Breaker 自身并发安全；OnOpen 的
// wasOpen/openedNow 判定对由本锁串行化——并行子步下避免熔断打开事件双发）。
type breakerState struct {
	mu  sync.Mutex
	br  breaker.Breaker
	gen breaker.GenBreaker // br 的代绑定扩展面；nil 时回落基础 Promise 语义
	now func() time.Time   // 测试注入时钟；nil = time.Now
}

func (s *breakerState) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// newBreakerState 构造熔断状态。trip<=0 / cooldown<=0 时不传对应选项——concurrency 的
// BreakerOption 对非法值直接 panic，而本层约定是「<=0 走内核缺省」。
func newBreakerState(name string, trip int, cooldown time.Duration) *breakerState {
	s := &breakerState{}
	opts := []breaker.BreakerOption{breaker.WithBreakerClock(s.clock)}
	if trip > 0 {
		opts = append(opts, breaker.WithConsecutiveFailures(trip))
	}
	if cooldown > 0 {
		opts = append(opts, breaker.WithCooldown(cooldown))
	}
	// 状态迁移钩子（批次五百八十二）：内核在状态机锁内逐次真实迁移回调一次
	// （from==to 不触发），宿主无需轮询 State() 判转移。回调里只读包级变量 +
	// 打点，不碰本 breaker（上游硬警告：反向调用会自锁死）。
	opts = append(opts, breaker.WithBreakerStateChangeEvent(func(ev breaker.StateChangeEvent) {
		if OnModelBreakerTransition != nil {
			OnModelBreakerTransition(ev.Meta.Name, ev.From.String(), ev.To.String())
		}
	}))
	// NewBreaker 而非 GetBreaker：后者按 name 全局共享，会让同名模型的多个装饰器
	// 串成同一熔断状态；本装饰器的状态归属是「每个 BreakerModel 一份、派生共享」。
	s.br = breaker.NewBreaker(name, opts...)
	s.gen, _ = s.br.(breaker.GenBreaker)
	return s
}

// allow 放行判定。三态分流，避免把 ctx 取消误报成熔断：
//   - nil：放行，调用方须回填 pass/fail（gen 有效）
//   - ErrCircuitOpen：熔断中，调用方秒败触发外层切备
//   - 其他：ctx 已取消等，与熔断无关，原样上抛
func (s *breakerState) allow(ctx context.Context) (breaker.Promise, uint64, error) {
	if s.gen != nil {
		return s.gen.AllowGen(ctx)
	}
	p, err := s.br.Allow(ctx)
	return p, 0, err
}

// record 记一次结果并返回「本次是否由闭合转打开」。
func (s *breakerState) record(ctx context.Context, p breaker.Promise, gen uint64, err error) (openedNow bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		if s.gen != nil {
			s.gen.SuccessGen(gen)
		} else {
			p.Pass()
		}
		return false
	}
	wasOpen := s.br.State() == breaker.StateOpen
	if s.gen != nil {
		// FailureGen 自带 ctx 门：ctx 已取消不消耗统计（与下方 record 的取消短路同口径）。
		s.gen.FailureGen(ctx, gen)
	} else {
		p.Fail()
	}
	return !wasOpen && s.br.State() == breaker.StateOpen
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

// NewBreakerModel 熔断装饰。trip=连续失败阈值，cooldown=冷却期（<=0 走内核缺省）。
func NewBreakerModel(inner einomodel.BaseChatModel, name string, trip int, cooldown time.Duration) *BreakerModel {
	return &BreakerModel{inner: inner, name: name, st: newBreakerState(name, trip, cooldown)}
}

// WithTools 工具绑定转发：派生实例共享同一熔断状态（不可变派生，eino 契约同 FailoverModel）。
func (m *BreakerModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	iw, ok := m.inner.(einomodel.ToolCallingChatModel)
	if !ok {
		return nil, ekiterrors.Newf("llm: breaker 内层模型 %s 不支持工具绑定（ToolCallingChatModel）", m.name)
	}
	w, err := iw.WithTools(tools)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "llm: breaker 内层模型 %s 绑定工具失败", m.name)
	}
	return &BreakerModel{inner: w, name: m.name, st: m.st, OnOpen: m.OnOpen}, nil
}

// allowGate 熔断放行门：熔断中返回「跳过并降级」错误；ctx 已取消等非熔断错误原样上抛。
func (m *BreakerModel) allowGate(ctx context.Context) (breaker.Promise, uint64, error) {
	p, gen, err := m.st.allow(ctx)
	if err == nil {
		return p, gen, nil
	}
	if errors.Is(err, breaker.ErrCircuitOpen) {
		return nil, gen, ekiterrors.Newf("llm: 模型 %s 熔断中（冷却期内跳过，直接降级）", m.name)
	}
	return nil, gen, err
}

// Generate 熔断中直接失败（外层 failover 据此切备）；放行则透传并记录成败。
func (m *BreakerModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	p, gen, err := m.allowGate(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := m.inner.Generate(ctx, input, opts...)
	m.record(ctx, p, gen, err)
	return resp, err
}

// Stream 与 Generate 同一熔断语义（首块前失败才可判定；已在流中失败无法计数重放）。
func (m *BreakerModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	p, gen, err := m.allowGate(ctx)
	if err != nil {
		return nil, err
	}
	sr, err := m.inner.Stream(ctx, input, opts...)
	m.record(ctx, p, gen, err)
	return sr, err
}

func (m *BreakerModel) record(ctx context.Context, p breaker.Promise, gen uint64, err error) {
	if err == nil {
		m.st.record(ctx, p, gen, nil)
		return
	}
	if ctx.Err() != nil {
		// 调用方取消/超时：不计入模型连续失败。丢弃本次放行（不 Pass 也不 Fail），
		// FailureGen 的 ctx 门本就跳过统计，此处短路避免触发无关的状态迁移判定。
		return
	}
	if m.st.record(ctx, p, gen, err) && m.OnOpen != nil {
		m.OnOpen(m.name, err.Error())
	}
}
