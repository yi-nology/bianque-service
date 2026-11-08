// notifier_effects.go 通知器 × 统一副作用队列的接线（方案 §4.2，批次五百二十八）。
//
// 这里只做一件新事：**终态报告卡从「fire-and-forget 一把梭」改成「先落库再执行」**。
// 其余通知调用点（审批卡/自动化/身份违规/链 notify）刻意不动——它们各自的兜底
// sweep 已经存在（approval-notify-sweep / identity-watch / alert-callback-sweep），
// 一次性全量迁移会把「安全路径的语义」一起挪动，属独立批次。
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

// dispatch 终态卡出口：有队列走队列，无队列/入队失败回落 fire-and-forget。
//
// 入队失败必须**回落**而不是只报错：队列是新增的可靠面，它挂了不该让原本能送达的
// 卡片跟着丢。回落路径与接线前逐字等价（send 内部自带 url 空短路）。
func (n *Notifier) dispatch(kind, key, md string) {
	text := plain(md)
	if q := n.effects; q != nil && n.url != "" {
		err := q.Enqueue(context.Background(), kind, key, pushPayload{Markdown: md, Text: text})
		if err == nil {
			return
		}
		log.Printf("[WARN] 副作用入队失败，回落直接推送: kind=%s key=%s err=%v", kind, key, err)
	}
	n.send(md, text)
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
