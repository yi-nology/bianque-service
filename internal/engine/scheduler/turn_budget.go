package scheduler

// 单轮 token 预算（scheduler.turn_token_budget，2026-12-04 43 实弹立项）。
//
// 问题域与 SessionTokenBudget 的分界：
//   - SessionTokenBudget（queue.BudgetState）只在**轮收尾**判「还要不要自动续跑」；
//   - 单轮内多环节/重试/工具循环照样能烧穿上下文——43 实弹一次四项巡检：68 次
//     LLM 调用、88.7 万 prompt token，模型越采越多、历史越滚越大，轮内的闸完全不拦。
//
// 本文件只做「按轮累计 + 达线协作取消一次」。取消复用既有 CancelCause 渠道
// （ctx 中止→各层按 Cause 归因→收尾 ActionFailed 落 failed 并明示原因），不新开
// 终态分支；已完成环节的产物已在事件/报告历史里，用户可继续追问或调大预算。

import (
	"fmt"
	"sync"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// turnBudget 单轮用量计数（键=session_id）。
//
// 并发面：同一会话的 faultChain 并行专家可能同刻回调 PublishUsage，故临界区加锁；
// 跨会话只是 map 读写（纳秒级），不做分片——单机并发会话规模远小于锁竞争阈值。
// fired 只让取消发生一次：达线后迟到的回调继续累加但不重复取消（CancelCause 幂等
// 但重复调用会覆盖 Cause，可能盖掉更准确的原始原因）。
//
// budgets 在 reset 时固化本轮的阈值：按链覆盖只在**轮开始时**解析一次，轮内
// 不受配置热更影响（同轮判定口径一致；配置变更下一轮生效）。
type turnBudget struct {
	mu      sync.Mutex
	used    map[string]int64
	fired   map[string]bool
	budgets map[string]int64
}

func newTurnBudget() *turnBudget {
	return &turnBudget{used: map[string]int64{}, fired: map[string]bool{}, budgets: map[string]int64{}}
}

// reset 新一轮开始（续跑轮也算新轮：计数必须归零，否则上一轮的用量会立刻击穿本轮）。
// 插入零值条目=「本会话正在轮内」的登记；轮外的迟到回调（收尾后 usage 才到）不建条目，
// 避免对已结束的轮误取消、也避免 map 无界增长。budget 为本轮阈值（<=0=本轮不限）。
func (b *turnBudget) reset(sessionID string, budget int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used[sessionID] = 0
	b.budgets[sessionID] = budget
	delete(b.fired, sessionID)
}

// clear 轮结束释放条目（防 map 随会话数无界增长）。
func (b *turnBudget) clear(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.used, sessionID)
	delete(b.budgets, sessionID)
	delete(b.fired, sessionID)
}

// budgetOf 本轮阈值（未 reset/已 clear ⇒ 0）。
func (b *turnBudget) budgetOf(sessionID string) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.budgets[sessionID]
}

// add 累加本轮用量，返回（累计值，本次是否首次跨线）。threshold<=0 时不判线。
func (b *turnBudget) add(sessionID string, tokens, threshold int64) (int64, bool) {
	if tokens <= 0 {
		return b.snapshot(sessionID), false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.used[sessionID]; !ok {
		return 0, false // 轮已结束/未认领：迟到回调不计
	}
	b.used[sessionID] += tokens
	used := b.used[sessionID]
	if threshold > 0 && used >= threshold && !b.fired[sessionID] {
		b.fired[sessionID] = true
		return used, true
	}
	return used, false
}

func (b *turnBudget) snapshot(sessionID string) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used[sessionID]
}

// turnBudget 惰性建（Scheduler 零值可用约定，见 scheduler.go 头注）。
func (s *Scheduler) turnBudget() *turnBudget {
	s.tbOnce.Do(func() { s.tb = newTurnBudget() })
	return s.tb
}

// turnBudgetFor 会话适用的单轮预算：按链覆盖（精确 slug，值>0）优先，否则全局。
//
// 覆盖只认会话钉扎的链（entry=chain 直派/绑定；PinnedExpert=链 slug）。意图选链
// 的会话不走覆盖——那是模型随机性面，保持全局闸（防绕过预算的隐路径）。
func (s *Scheduler) turnBudgetFor(sess *model.Session) int64 {
	if sess != nil && len(s.d().TurnTokenBudgetByChain) > 0 {
		if v, ok := s.d().TurnTokenBudgetByChain[sess.PinnedExpert]; ok && v > 0 {
			return v
		}
	}
	return s.d().TurnTokenBudget
}

// resetTurnBudget 轮开始（HandleTask 认领成功后调用），同时固化本轮阈值。
func (s *Scheduler) resetTurnBudget(sess *model.Session) {
	if sess == nil {
		return
	}
	s.turnBudget().reset(sess.SessionID, s.turnBudgetFor(sess))
}

// chargeTurnTokens 单次 LLM 调用后的用量记账 + 达线取消。
//
// 在 PublishUsage 的**落账之后**调用：用量已真实发生，迟一步判定不影响准确性；
// 预算<=0（缺省）直接返回，存量零行为变化。阈值取 reset 时固化的本轮值
// （全局或按链覆盖），不在每次回调重解析配置。
func (s *Scheduler) chargeTurnTokens(sessionID string, tokens int64) {
	budget := s.turnBudget().budgetOf(sessionID)
	if budget <= 0 || sessionID == "" {
		return
	}
	used, fire := s.turnBudget().add(sessionID, tokens, budget)
	if !fire {
		return
	}
	s.logf("单轮 token 预算耗尽 session=%s used=%d budget=%d —— 协作取消本轮", sessionID, used, budget)
	s.CancelCause(sessionID, fmt.Errorf("%w（本轮已用 %d token ≥ 预算 %d；已完成环节保留在历史，可继续追问或调大 scheduler.turn_token_budget）",
		contract.ErrTurnTokenBudget, used, budget))
}
