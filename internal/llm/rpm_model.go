// Package llm — RPMModel：每模型名 RPM 令牌桶节奏器（批739c）。
//
// 背景：43 实弹 sess-1201-jsqt7xau——dispatch_explore 3 路并发 + 主环 + spawn 专家
// 并发调 LLM 打爆上游网关 per-model RPM（attempt_retried×23，49 调用 12 分钟）。
// Governor 限在飞并发数，限不了速率；RetryModel 指数退避在多路并发下互相踩踏。
// 本件按模型名做令牌桶（oekit TokenBucket，rps=rpm/60），Wait 排队取令牌后放行，
// 与 Governor 正交（限速在闸外，等待不计在飞额度）。
package llm

import (
	"context"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/concurrency/ratelimit"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// rpmTTL limiter 按模型名懒建+TTL 回收。
const rpmTTL = 30 * time.Minute

// rpmStore 按模型名惰性令牌桶仓（主链/备链/deep/judge 全链共享一把——网关 RPM 按模型名计）。
type rpmStore struct {
	inner *ratelimit.KeyedLimiter
}

// newRPMStore rpm<=0 返回 nil（链上无此装饰层，零开销直通）。
func newRPMStore(rpm, burst int) *rpmStore {
	if rpm <= 0 {
		return nil
	}
	if burst <= 0 {
		burst = rpm
	}
	return &rpmStore{
		inner: ratelimit.NewKeyedLimiter(func() ratelimit.Limiter {
			return ratelimit.NewTokenBucketFloat(float64(rpm)/60.0, burst)
		}, rpmTTL),
	}
}

// RPMModel 令牌桶节奏装饰器（ToolCallingChatModel 契约，先例 BreakerModel）。
type RPMModel struct {
	inner einomodel.ToolCallingChatModel
	name  string
	store *rpmStore
}

var _ einomodel.ToolCallingChatModel = (*RPMModel)(nil)

// Generate 先取令牌（ctx 取消于排队中=放弃本次调用）再放行。
func (m *RPMModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	lim := m.store.inner.Get(m.name)
	if err := lim.Wait(ctx); err != nil {
		return nil, ekiterrors.Wrapf(err, "rpm wait %s", m.name)
	}
	return m.inner.Generate(ctx, input, opts...)
}

// Stream 同样先取令牌（流式也是一次上游调用，同一 RPM 预算）。
func (m *RPMModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	lim := m.store.inner.Get(m.name)
	if err := lim.Wait(ctx); err != nil {
		return nil, ekiterrors.Wrapf(err, "rpm wait %s", m.name)
	}
	return m.inner.Stream(ctx, input, opts...)
}

// WithTools 派生共享同一 limiter 状态（批676 教训：工具路径必经派生，丢层=限速只在
// 无工具路径生效）。
func (m *RPMModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	inner, err := m.inner.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return withRPM(inner, m.name, m.store), nil
}

// withRPM 装饰入口：store 为 nil 原样返回（未配置=链形状不变）。
func withRPM(m einomodel.ToolCallingChatModel, modelName string, store *rpmStore) einomodel.ToolCallingChatModel {
	if store == nil {
		return m
	}
	return &RPMModel{inner: m, name: modelName, store: store}
}
