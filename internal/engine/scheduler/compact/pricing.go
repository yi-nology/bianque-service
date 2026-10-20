package compact

// LLM 用量计价（llm_usage 事件出口的计价侧）。
//
// 计价口径与判据见 priceOf 的长注释（台账 §4.3 #19 成本完备性）——「价格未知」与
// 「成本为 0」在 cost_usd 上不可区分：0 可能是免费模型，也可能是运维没配价。

import (
	akllm "github.com/oagentkit/llm"
)

// PriceOf 按模型名匹配定价表估算单次调用成本（USD），并返回**计价状态**。
//
// 口径（与 conf llm.pricing 的声明一致）：**只认运维显式配过的键**。
// oagentkit/llm v0.13.0 的 PriceTable 内建了参考价表（2026-10-20 快照，文件头
// 明说「必然滞后于厂商公告」）——若直接采信内建价，会把「运维没配价的模型」
// 变成有成本的，与 conf 声明「配了控制台才显示成本估算」相悖。故查表后按命中键
// 回查运维 map：查不到即「未配价」→ 0（不阻塞记账，与存量口径一致）。
//
// 顺带修掉旧 PriceOf 的「最长前缀回落」：同主干异价 SKU（gpt-4o-mini 命中
// gpt-4o）会被静默误定价——上游新查价 API 有意不再提供该行为，本仓同步跟上。
// 归一化（去部署前缀 / 去日期后缀）保留：运维配 `mimo-v2.5-pro` 仍能盖住
// `mimo-v2.5-pro-20250101` 这类变体。
//
// # 为什么要返回计价状态而不是只返回成本（台账 §4.3 #19 成本完备性）
//
// 「价格未知」与「成本为 0」在 cost_usd 上**不可区分**：0 可能是免费模型，
// 也可能是运维没配价。前者不是问题，后者是**账目缺口**——成本账是空的，
// 而运维看到的是「成本 0」，无从知道是「没花钱」还是「没计价」。
// 上游 oagentkit/llm 的 PriceStatus（PricePriced/PriceUnpriced）正是这条语义，
// 本仓直接采用它的类型，判定面与上游一致（不再自造布尔）。
func (cx *Compactor) PriceOf(model string, prompt, completion int) (float64, akllm.PriceStatus) {
	pricing := make(map[string]akllm.Price, len(cx.Deps().Pricing))
	for name, p := range cx.Deps().Pricing {
		pricing[name] = akllm.Price{InputPerM: p.InputPerM, OutputPerM: p.OutputPerM}
	}
	if len(pricing) == 0 {
		return 0, akllm.PriceUnpriced
	}
	price, hit := akllm.NewPriceTable(pricing).Lookup(model)
	if !hit.Found() {
		return 0, akllm.PriceUnpriced
	}
	// 只认运维显式配过的键：内建参考价不进本仓成本口径（见上方口径说明）。
	if _, ok := pricing[hit.Key]; !ok {
		return 0, akllm.PriceUnpriced
	}
	return price.CostOf(prompt, completion), akllm.PricePriced
}
