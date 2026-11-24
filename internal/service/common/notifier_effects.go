// notifier_effects.go 通知器 × 统一副作用队列的接线（方案 §4.2，批次五百二十八）。
//
// 批次五百二十八：终态报告卡从「fire-and-forget 一把梭」改成「先落库再执行」。
// 批次五百三十二：审批卡 / 自动化终态卡 / 身份违规通知统一改成**送达才落标记**——
// 它们各自的兜底 sweep（approval-notify-sweep / identity-watch）只有在实时路**不抢先
// 标记**时才真的能兜住；而「先标记后发送」正是让扫帚自己失明的写法。链 notify 的返回值
// 本身是决策面（批次五百三十三改成同步送达判定）。
//
// 批次五百三十四：**审批结果卡**（决策/超时/取消 + ask_user 提问结局）也走队列。判据是
// 「有没有第二条送达路径」——创建卡有 approval-notify-sweep 补推，结果卡**既无标记也无
// 补推**，通道失败即永久静默，而它恰是决策人唯一的即时对账面。
package common

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"git.enjoye.top/enjoydream/bianque/internal/effects"
)

// pushPayload push 类载荷：md 是 markdown 原文（wecom/dingtalk 用），text 是纯文本
// （feishu/raw 用）。两者都在入队时定稿——**执行器不许回头查业务表取值**，否则
// 「先落库再执行」会退化成「执行时再读一遍当刻状态」。
type pushPayload struct {
	Markdown string `json:"markdown"`
	Text     string `json:"text"`
}

// SessionFinishedKey 会话终态报告卡的幂等键：同一会话只该有一张终态卡。
// 重入 = 替换卡片内容并立即到期（例如先 failed 后人工复核转 needs_review）。
func SessionFinishedKey(sessionID string) string { return "session:" + sessionID + ":final" }

// ApprovalDecidedKey 审批结果卡的幂等键（批次五百三十四）：一张单只收口一次，重入
// 即替换卡片内容。**两条分族（审批单/ask_user 提问）共用本键**——同一张单不可能既是
// 审批单又是提问单（RequestType 是单一取值），分两个键只会让「哪张卡发过」更难查。
func ApprovalDecidedKey(approvalID string) string { return "approval:" + approvalID + ":decided" }

// AutomationFailedKey 自动化触发失败卡的幂等键（批次五百三十六）：**键里必须带发生序号**。
//
// occurrence 是 timertask 的 Task.ID（= auto:<automation>:<fireTS>）——同一拍重挂/多副本
// 重复 Send 产出字节级一致的 ID，不同拍则不同。这正好对上队列的两个约束：同一拍重入要幂等
// （一张卡），不同拍是**两条不同的事实**（先失败、修好、再失败）。
//
// 反面教材就是稳定键 automation:<id>:failed：队列重入只替换 payload、**attempts 不清零**，
// 于是「再次失败」会把已死信的行重新激活并立刻再次死信——卡片照样出不去，只是队列里多一行。
func AutomationFailedKey(occurrence string) string { return "automation:failed:" + occurrence }

// AutomationHealthKey 连败健康卡幂等键（批681）：id+连败档位——同档重放一张卡，
// 不同档（3/6/9…）各自独立一条事实。
func AutomationHealthKey(occurrence string) string { return "automation_health:" + occurrence }

// SetEffectQueue 挂统一副作用队列（nil = 未装配，行为回到 fire-and-forget）。
func (n *Notifier) SetEffectQueue(q *effects.Queue) {
	if n == nil {
		return
	}
	n.effects = q
}

// EffectQueue 当前挂的队列（诊断/单测读取）。
func (n *Notifier) EffectQueue() *effects.Queue {
	if n == nil {
		return nil
	}
	return n.effects
}

// dispatch 终态卡出口：有队列走队列，无队列/入队失败一律回落**同步**送达。
//
// 回落必须**同步可判**、不能 fire-and-forget：队列是新增的可靠面，它挂了不该让原本能
// 送达的卡片跟着丢；但更不能让「没送到」看起来像「送到了」——这个返回值就是调用方落
// 「已通知」标记的判据（automation/manual 的 outcome_notified_at，批次五百三十二）。
// 两条回落路径（入队失败、队列未装配）此前一条可判一条不可判，批次五百三十七拉齐。
func (n *Notifier) dispatch(kind, key, md string) error {
	text := plain(md)
	if q := n.effects; q != nil && n.url != "" {
		err := q.Enqueue(context.Background(), kind, key, pushPayload{Markdown: md, Text: text})
		if err == nil {
			return nil
		}
		log.Printf("[WARN] 副作用入队失败，回落直接推送: kind=%s key=%s err=%v", kind, key, err)
		// 回落走**同步**送达：此刻已不在正常路径上，「能判错」比「不阻塞」更重要——调用方
		// 据此决定要不要落「已通知」标记（批次五百三十二）。异步回落会让标记重新变成猜测。
		return n.Deliver(md, text)
	}
	// 未装配队列：**不许退回「不可判」**（批次五百三十七）。旧实现在这里走 fire-and-forget
	// 的 send 并返回 nil，可这个返回值正是调用方落「已通知」标记的依据——队列装配失败
	// （Register 撞车 ⇒ setupEffects 返回 nil，生产可发生）的降级期，等于把「没送到」报成
	// 「已送达」，标记一落，补推扫帚就再也看不见那张卡（「标记先行」换了件外衣）。
	//
	// 改同步 Deliver：有 url 就如实判错，url 空（没配 webhook）返回 nil——「按设计不推」
	// 不是失败。代价是调用方最多等一次 5s 超时；降级期「能判错」比「不阻塞」更重要
	// （同批次五百三十二的取舍）。
	return n.Deliver(md, text)
}

// PushHandler push 类执行器（装配面：queue.Register(effects.KindPush, notify.PushHandler())）。
//
// 载荷坏掉不是「暂时不能做」，是真的做不成了 => 返回普通错误，让队列按退避重试、
// 最终转死信并在诊断面可见。**不吞**：吞掉就是「悄悄当成送达」。
func (n *Notifier) PushHandler() effects.Handler {
	return func(ctx context.Context, e effects.Effect) error {
		var p pushPayload
		if err := json.Unmarshal([]byte(e.Payload), &p); err != nil {
			return fmt.Errorf("push 载荷解析失败: %w", err)
		}
		if p.Markdown == "" {
			return fmt.Errorf("push 载荷为空（key=%s）", e.Key)
		}
		return n.Deliver(p.Markdown, p.Text)
	}
}
