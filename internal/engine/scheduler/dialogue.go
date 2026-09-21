package scheduler

import (
	"context"
	"encoding/json"
	"strings"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 跨轮对话记忆面：历史组装 + 用户输入事件出口（多轮续跑）。

// 对话历史组装上限（P3-3 截断链单源，limits.go）：近 8 条用户输入（单条截 300 字）+
// 上一轮结论（截 1600 字）。
const (
	histMaxTurns   = CapHistoryTurns
	histMaxTurnLen = CapHistoryTurn
	histMaxReport  = CapHistoryReport
)

// dialogueHistory 跨轮对话历史（多轮续跑的记忆面）：此前各轮用户输入 + 上一轮系统结论。
// 只喂 LLM 面；确定性词表匹配仍用原始输入（历史文本里的「执行」「检查」等词进词表层
// 会把任意追问误判成处置/巡检意图）。首轮（无 FinalReport）返回空。
func (s *Scheduler) dialogueHistory(ctx context.Context, sess *model.Session, curInput string) string {
	if sess.FinalReport == "" {
		return ""
	}
	evs, err := repo.ListEventsByType(ctx, s.d().DB, sess.SessionID, eventbus.EventUserInput, histMaxTurns+1)
	if err != nil {
		return ""
	}
	// 末一条即本轮输入（svc 在注入时发布恰好一次）：历史只保留此前各轮。
	if n := len(evs); n > 0 && userInputText(evs[n-1]) == strings.TrimSpace(curInput) {
		evs = evs[:n-1]
	}
	if len(evs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("【历史对话】")
	for _, ev := range evs {
		b.WriteString("\n用户：")
		b.WriteString(textutil.TruncEllipsis(userInputText(ev), histMaxTurnLen))
	}
	b.WriteString("\n上一轮系统结论：")
	b.WriteString(textutil.TruncEllipsis(strings.TrimSpace(sess.FinalReport), histMaxReport))
	return b.String()
}

// userInputText 从 user_input 事件 payload 取文本。
func userInputText(ev model.Event) string {
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return ""
	}
	return strings.TrimSpace(p.Text)
}

// queuedInput 已被真队列消费面取代（queue.go queuedInputs，P1-1）——bq_session_input
// 逐条记账后，收尾续跑判定读队列表而非 pending_input 列。

// PublishSessionCancelled created 态会话的取消留痕：尚未被 dispatcher 认领的会话没有
// 编排协程，HandleTask 尾段不会补发终局事件——缺这条事件时间线对取消完全无痕，且
// 排队气泡的 dropped 判定（依赖其后存在非 steered 的 cancelled 终局）永不成立，
// 气泡永久卡「排队中」。svc 层在 created→cancelled 迁移成功后调用。
func (s *Scheduler) PublishSessionCancelled(sessionID, caseID, reason string) {
	payload := map[string]any{"status": model.SessionCancelled}
	if reason != "" {
		payload["error"] = reason
	}
	s.pub(sessionID, caseID, nil, eventbus.EventSessionFinished, "warn", payload)
}

// PublishSessionCancelRequested 跨副本取消控制事件（P2-1）：执行副本信号未命中时由
// Cancel API 发布，各副本 WatchCancelRequests 轮询命中本副本句柄即协作中止。
func (s *Scheduler) PublishSessionCancelRequested(sessionID, caseID, operator string) {
	s.pub(sessionID, caseID, nil, eventbus.EventSessionCancelRequested, "warn",
		map[string]any{"operator": operator, "cross_replica": true})
}

// PublishUserInput 用户输入事件出口（SessionSvc 创建/注入时调用）：用户侧对话留痕——
// 时间线可见，且是下一轮跨轮历史（dialogueHistory）的数据源。queued=true 表示运行中
// 注入排队（本轮不消费）；takeover=true 表示接管注入（前端显示「接管中」，当前轮将以
// 本消息重启——ErrSteered 协作中止，见 HandleTask 收尾）。
func (s *Scheduler) PublishUserInput(sessionID, caseID, text string, queued, takeover bool) {
	payload := map[string]any{"text": textutil.TruncEllipsis(text, CapUserInputEvent)}
	if queued {
		payload["queued"] = true
	}
	if takeover {
		payload["takeover"] = true
	}
	s.pub(sessionID, caseID, nil, eventbus.EventUserInput, "info", payload)
}
