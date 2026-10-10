package llm

import (
	"time"

	"git.enjoye.top/enjoydream/ekit/pkg/ratelimit"
)

// AuxBudget 辅助 LLM 调用预算闸（批次二百八十三，octop-harness 1.0.2 反面教训：
// 记忆蒸馏类辅助调用切到推理档模型后成本失控，被迫紧急加 hourly 预算与单次调用
// 封顶）。蒸馏族辅助 slug（memory-distill / memory-page / runbook-distill）与主
// 对话共享的只有 GovernorModel 在飞并发闸，没有「每小时总次数」预算——会话风暴
// 或恢复环重放会让 best-effort 的蒸馏面烧掉主对话配额。
//
// 语义：每 slug 独立滑动窗口（ekit ratelimit 复用，勿手搓限频窗纪律在案）；打满
// 即由调用方跳过本轮——fail-soft，蒸馏族本就 best-effort（失败只 WARN 不影响主
// 链路），预算耗尽同语义。nil 接收者=不限（conf 显式关闭形态），调用方免判空。
type AuxBudget struct {
	limiter *ratelimit.KeyedLimiter
	limit   int
}

// NewAuxBudget 每小时预算（<=0=不限，返回 nil——组合根直接注入 nil 即可）。
func NewAuxBudget(hourlyCalls int) *AuxBudget {
	return newAuxBudgetWindow(time.Hour, hourlyCalls)
}

// Limit 每窗口上限（0=不限）。观测/报错文案用。
func (b *AuxBudget) Limit() int {
	if b == nil {
		return 0
	}
	return b.limit
}

// Allow 放行一次辅助调用（按 slug 隔离窗口；nil 预算=恒放行）。
func (b *AuxBudget) Allow(slug string) bool {
	if b == nil {
		return true
	}
	return b.limiter.Allow(slug)
}

// newAuxBudgetWindow 测试缝：窗口时长可缩短（生产恒 1h）。
func newAuxBudgetWindow(window time.Duration, limit int) *AuxBudget {
	if limit <= 0 {
		return nil
	}
	return &AuxBudget{
		// KeyedLimiter 空闲 ttl 到期回收 key=计数清零，ttl 必须大于窗口；辅助
		// slug 只有固定几个 key，2×窗口 的回收余量足够。
		limiter: ratelimit.NewKeyedLimiter(func() ratelimit.Limiter {
			return ratelimit.NewSlidingWindow(window, limit)
		}, 2*window),
		limit: limit,
	}
}
