package llm

// 模型调用并发治理（批次四十四，对标 ZCode workflow-concurrency-governor + 尝试级
// 准入闸门）：按模型名限在飞调用数。扇出场景（故障链 4 路并行专项、巡检多域采集、
// 并行链分支）会同时打同一端点，配额型供应商直接 429 风暴——breaker 是被动熔断
// （失败后断），本闸门是主动限流（在飞数封顶），两者互补。
//
// 语义：Acquire 按键取令牌（channel 令牌队列，先到先得）；ctx 取消时排队者带
// ctx.Err() 退出；release 归还令牌。cap<=0 = 不限（零开销直通）。
// 观测口径：排队等待计入调用耗时（与 ZCode「退避 sleep 不持票」的准入票据不同——
// 扁鹊取排队计入的简版，等待本身可观测为调用变慢）。

import (
	"context"
	"fmt"

	ekitsyncx "git.enjoye.top/enjoydream/ekit/pkg/syncx"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// KeyedGate 按键在飞上限闸门：实现单源 ekit/pkg/syncx（ekit v0.34.0 起收编——
// channel 令牌先到先得、ctx 取消排队退出、release 幂等；ekit 侧带完整单测）。
type KeyedGate = ekitsyncx.KeyedGate

// NewKeyedGate 构造；cap<=0 = 不限（Acquire 直通）。
func NewKeyedGate(cap int) *KeyedGate { return ekitsyncx.NewKeyedGate(cap) }

// GovernorModel 并发治理装饰模型（与 BreakerModel 同形态：WithTools 派生共享闸门）。
// 在飞数按模型名封顶；Generate/Stream 皆治理（Stream 的释放点在调用返回处——扁鹊
// 全链非流式，若未来启用流式，释放点应移到流排空处）。
type GovernorModel struct {
	inner einomodel.BaseChatModel
	name  string
	gate  *KeyedGate
}

var _ einomodel.ToolCallingChatModel = (*GovernorModel)(nil)

// NewGovernorModel 并发治理装饰（gate 由路由器构建，全链共享同一闸门）。
func NewGovernorModel(inner einomodel.BaseChatModel, name string, gate *KeyedGate) *GovernorModel {
	return &GovernorModel{inner: inner, name: name, gate: gate}
}

// WithTools 工具绑定转发：派生实例共享同一闸门（eino 契约同 BreakerModel）。
func (m *GovernorModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	iw, ok := m.inner.(einomodel.ToolCallingChatModel)
	if !ok {
		return nil, fmt.Errorf("llm: governor 内层模型 %s 不支持工具绑定（ToolCallingChatModel）", m.name)
	}
	w, err := iw.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &GovernorModel{inner: w, name: m.name, gate: m.gate}, nil
}

// Generate 限在飞透传。
func (m *GovernorModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	release, err := m.gate.Acquire(ctx, m.name)
	if err != nil {
		return nil, err
	}
	defer release()
	return m.inner.Generate(ctx, input, opts...)
}

// Stream 限在飞透传（释放点=调用返回；扁鹊全链非流式）。
func (m *GovernorModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	release, err := m.gate.Acquire(ctx, m.name)
	if err != nil {
		return nil, err
	}
	defer release()
	return m.inner.Stream(ctx, input, opts...)
}
