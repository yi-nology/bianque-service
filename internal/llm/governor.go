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
//
// ⭐ 装饰器本体已收编 oagentkit/llm/wrap.GovernorModel（llm#198，批次五百六十九）：
// 上游实现带 IsCallbacksEnabled 透传（eino components.Checker，防 usage 双计）与
// 「WithTools 派生共享闸门」契约测试；本包只留 KeyedGate 构造别名（装配面稳定）。

import (
	ekitsyncx "github.com/oekit/concurrency/syncx"
)

// KeyedGate 按键在飞上限闸门：实现单源 ekit/pkg/syncx（ekit v0.34.0 起收编——
// channel 令牌先到先得、ctx 取消排队退出、release 幂等；ekit 侧带完整单测）。
type KeyedGate = ekitsyncx.KeyedGate

// NewKeyedGate 构造；cap<=0 = 不限（Acquire 直通）。
func NewKeyedGate(cap int) *KeyedGate { return ekitsyncx.NewKeyedGate(cap) }
