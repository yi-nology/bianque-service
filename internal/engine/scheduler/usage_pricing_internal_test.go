package scheduler

// 计价状态：把「价格未知」与「成本为 0」分开（台账 §4.3 #19 成本完备性）。
//
// 缺陷形态：priceOf 此前只返回成本，「运维没配价」与「免费模型」都落成 0——
// 账单上不可区分，运维看到的是「成本 0」，无从知道是「没花钱」还是「没计价」。
// 本文件钉住：未配价 → PriceUnpriced；显式配 0 单价 → PricePriced（成本 0）。

import (
	"testing"

	akllm "github.com/oagentkit/llm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func TestPriceOfDistinguishesUnpricedFromFree(t *testing.T) {
	s := New(contract.Deps{Pricing: map[string]contract.ModelPricing{
		"paid-model":    {InputPerM: 1, OutputPerM: 2},
		"free-model":    {InputPerM: 0, OutputPerM: 0},
		"gpt-4o":        {InputPerM: 2.5, OutputPerM: 10},
		"mimo-v2.5-pro": {InputPerM: 1.5, OutputPerM: 6},
	}})
	cx := s.Compactor()

	// 已配价：成本 + PricePriced
	cost, status := cx.PriceOf("paid-model", 1_000_000, 1_000_000)
	if cost != 3 || status != akllm.PricePriced {
		t.Fatalf("已配价模型应给出成本与 PricePriced: cost=%v status=%v", cost, status)
	}

	// 显式配 0 单价（免费模型）：成本 0，但状态是 PricePriced —— 与未配价可区分。
	cost, status = cx.PriceOf("free-model", 1_000_000, 1_000_000)
	if cost != 0 || status != akllm.PricePriced {
		t.Fatalf("免费模型应为 cost=0 且 PricePriced: cost=%v status=%v", cost, status)
	}

	// 未配价：成本 0，状态 PriceUnpriced。
	cost, status = cx.PriceOf("not-configured", 1_000_000, 1_000_000)
	if cost != 0 || status != akllm.PriceUnpriced {
		t.Fatalf("未配价模型应为 cost=0 且 PriceUnpriced: cost=%v status=%v", cost, status)
	}

	// 归一化命中：运维配 `mimo-v2.5-pro` 应盖住 `mimo-v2.5-pro-20250101`。
	cost, status = cx.PriceOf("mimo-v2.5-pro-20250101", 1_000_000, 1_000_000)
	if status != akllm.PricePriced || cost != 7.5 {
		t.Fatalf("归一化命中应判为已配价: cost=%v status=%v", cost, status)
	}

	// 不做最长前缀回落：配了 gpt-4o 不能盖住 gpt-4o-mini（同主干异价 SKU）。
	cost, status = cx.PriceOf("gpt-4o-mini", 1_000_000, 1_000_000)
	if status != akllm.PriceUnpriced || cost != 0 {
		t.Fatalf("异价 SKU 不应被前缀回落定价: cost=%v status=%v", cost, status)
	}
}

// 定价表整体为空 → 一律 PriceUnpriced（没配价 ≠ 免费）。
func TestPriceOfEmptyPricingIsUnpriced(t *testing.T) {
	s := New(contract.Deps{})
	cost, status := s.Compactor().PriceOf("any-model", 1000, 1000)
	if cost != 0 || status != akllm.PriceUnpriced {
		t.Fatalf("空定价表应为 PriceUnpriced: cost=%v status=%v", cost, status)
	}
}

// UnpricedModels：启动期点名用，判据必须与运行期计价同源。
func TestUnpricedModels(t *testing.T) {
	pricing := map[string]contract.ModelPricing{
		"paid-model":    {InputPerM: 1, OutputPerM: 2},
		"free-model":    {InputPerM: 0, OutputPerM: 0},
		"mimo-v2.5-pro": {InputPerM: 1.5, OutputPerM: 6},
	}
	got := UnpricedModels(pricing, []string{
		"paid-model", "free-model", "not-configured", "mimo-v2.5-pro-20250101",
		"not-configured", "gpt-4o-mini", "",
	})
	want := []string{"not-configured", "gpt-4o-mini"}
	if len(got) != len(want) {
		t.Fatalf("缺价模型清单异常: got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("缺价模型清单异常: got=%v want=%v", got, want)
		}
	}

	// 定价表为空 → 全部缺价（去重、保序）。
	all := UnpricedModels(nil, []string{"a", "b", "a", ""})
	if len(all) != 2 || all[0] != "a" || all[1] != "b" {
		t.Fatalf("空定价表应点名全部模型: got=%v", all)
	}

	// 全部覆盖 → 空清单。
	if got := UnpricedModels(pricing, []string{"paid-model", "free-model"}); len(got) != 0 {
		t.Fatalf("全覆盖不应有缺价项: got=%v", got)
	}
}
