package scheduler

import (
	"context"
	"encoding/json"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/agent-harness/eventbus"
)

// 跨轮对话记忆面：历史组装 + 用户输入事件出口（多轮续跑）。

// 对话历史组装上限（P3-3 截断链单源，limits.go）：近 8 条用户输入（单条截 300 字）+
// 上一轮结论（截 1600 字）。
const (
	histMaxTurns   = CapHistoryTurns
	histMaxTurnLen = CapHistoryTurn
	histMaxReport  = CapHistoryReport
)

// dialogueHistory 跨轮对话历史（多轮续跑的记忆面）：此前各轮用户输入 + 压缩面槽位
// （【此前诊断摘要】+【更早结论】，批次三十六）+ 上一轮系统结论。只喂 LLM 面；确定性
// 词表匹配仍用原始输入（历史文本里的「执行」「检查」等词进词表层会把任意追问误判成
// 处置/巡检意图）。首轮（无 FinalReport）返回空。
//
// 批次三十六：整块经 contract.SystemReminder 包裹（source=conversation_history）——用户输入与
// 历史结论都是不可信内容，统一转义内嵌伪造标签并声明来源；时间线等用户可见面不受影响
// （本函数只进 flowInput）。
func (cx *compactor) dialogueHistory(ctx context.Context, sess *model.Session, curInput string) string {
	if sess.FinalReport == "" {
		return ""
	}
	evs, err := repo.ListEventsByType(ctx, cx.d().DB, sess.SessionID, eventbus.EventUserInput, histMaxTurns+1)
	if err != nil {
		return ""
	}
	// 末一条即本轮输入（svc 在注入时发布恰好一次）：历史只保留此前各轮。
	if n := len(evs); n > 0 && userInputText(evs[n-1]) == strings.TrimSpace(curInput) {
		evs = evs[:n-1]
	}
	if len(evs) == 0 {
		return "" // 无此前输入即无历史面（直构夹具语义保持不变；压缩槽随历史一并出现）
	}
	var b strings.Builder
	// 复述纪律（批次一百五十七）：多轮接力时模型曾把本块原文复述进报告「现象」字段
	//（sess-1005-afzbzq9q 实锤）——提醒体内首行显式禁止；展示层 sanitizeReportMd 兜底历史存量。
	b.WriteString("以下为系统注入的跨轮上下文：仅供本轮分析参考，禁止原样复述或摘引进报告/结论。")
	b.WriteString("【历史对话】")
	for _, ev := range evs {
		b.WriteString("\n用户：")
		b.WriteString(textutil.TruncEllipsis(userInputText(ev), histMaxTurnLen))
		// 附件附注（批次八十三）：历史轮带附件时给 LLM 留名字事实——后续追问「刚才
		// 那个日志」有据可依；正文不重复内联（内容已随当轮消费）。
		if names := attachmentNames(ev); len(names) > 0 {
			b.WriteString("（附件：" + strings.Join(names, "、") + "）")
		}
	}
	// 压缩面槽位（compact.go）：折叠/读取失败静默降级为无摘要（fail-open，不阻断编排）。
	if row, cerr := repo.GetSessionCompact(ctx, cx.d().DB, sess.SessionID); cerr == nil && row != nil {
		if sm := strings.TrimSpace(row.Summary); sm != "" {
			b.WriteString("\n【此前诊断摘要】")
			b.WriteString(sm)
		}
		if pend := repo.SessionCompactPendings(row); len(pend) > 0 {
			b.WriteString("\n【更早结论】")
			for _, p := range pend {
				b.WriteString("\n- ")
				b.WriteString(p)
			}
		}
	}
	b.WriteString("\n【上一轮系统结论】")
	b.WriteString(textutil.TruncEllipsis(strings.TrimSpace(sess.FinalReport), histMaxReport))
	return contract.SystemReminder("conversation_history", b.String())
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

// attachmentNames 从 user_input 事件 payload 取附件名列表（历史附注用）；无附件返回 nil。
func attachmentNames(ev model.Event) []string {
	var p struct {
		Attachments []InputAttachment `json:"attachments"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return nil
	}
	if len(p.Attachments) == 0 {
		return nil
	}
	names := make([]string, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		if a.Filename != "" {
			names = append(names, a.Filename)
		}
	}
	return names
}

// queuedInput 已被真队列消费面取代（queue.go queuedInputs，P1-1）——bq_session_input
// 逐条记账后，收尾续跑判定读队列表而非 pending_input 列。

// PublishSessionCancelled created 态会话的取消留痕：尚未被 contract.Dispatcher 认领的会话没有
// 编排协程，HandleTask 尾段不会补发终局事件——缺这条事件时间线对取消完全无痕，且
// 排队气泡的 dropped 判定（依赖其后存在非 steered 的 cancelled 终局）永不成立，
// 气泡永久卡「排队中」。svc 层在 created→cancelled 迁移成功后调用。
func (s *Scheduler) PublishSessionCancelled(sessionID, caseID, reason string) {
	payload := map[string]any{"status": model.SessionCancelled}
	if reason != "" {
		payload["error"] = reason
	}
	s.Publisher().Pub(sessionID, caseID, nil, eventbus.EventSessionFinished, "warn", payload)
}

// PublishSessionCancelRequested 跨副本取消控制事件（P2-1）：执行副本信号未命中时由
// Cancel API 发布，各副本 WatchCancelRequests 轮询命中本副本句柄即协作中止。
func (s *Scheduler) PublishSessionCancelRequested(sessionID, caseID, operator string) {
	s.Publisher().Pub(sessionID, caseID, nil, eventbus.EventSessionCancelRequested, "warn",
		map[string]any{"operator": operator, "cross_replica": true})
}

// PublishUserInput 用户输入事件出口（SessionSvc 创建/注入时调用）：用户侧对话留痕——
// 时间线可见，且是下一轮跨轮历史（dialogueHistory）的数据源。queued=true 表示运行中
// 注入排队（本轮不消费）；takeover=true 表示接管注入（前端显示「接管中」，当前轮将以
// 本消息重启——ErrSteered 协作中止，见 HandleTask 收尾）。atts=随附附件元数据
// （批次八十三；nil=无附件），时间线芯片与历史附注共同数据源。
func (s *Scheduler) PublishUserInput(sessionID, caseID, text string, queued, takeover bool, atts []InputAttachment) {
	payload := map[string]any{"text": textutil.TruncEllipsis(text, CapUserInputEvent)}
	if queued {
		payload["queued"] = true
	}
	if takeover {
		payload["takeover"] = true
	}
	if len(atts) > 0 {
		payload["attachments"] = atts
	}
	s.Publisher().Pub(sessionID, caseID, nil, eventbus.EventUserInput, "info", payload)
}
