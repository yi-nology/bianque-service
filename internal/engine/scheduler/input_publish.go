package scheduler

// 用户输入事件出口（多轮续跑的输入侧留痕）。
//
// 「跨轮对话记忆面」（历史装配 + 压缩面槽位）已随 compact 簇独立成包——本文件只留
// 三个 *Scheduler 发布方法：它们是**宿主对外 API**（service 层创建/注入会话时调用），
// 与压缩/装配不是同一件事。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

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

// PublishSessionPaused 暂停状态落库后的时间线留痕（#28）：暂停是协作式的，引擎在
// 波次边界才真正让行——本事件锚定「用户已暂停」，当前节点的收尾仍可能继续若干秒。
func (s *Scheduler) PublishSessionPaused(sessionID, caseID string) {
	s.Publisher().PubEvent(sessionID, caseID, nil, events.SessionPaused())
}

// PublishSessionResumed 恢复状态落库后的时间线留痕（#28）：下一波继续同一轮。
func (s *Scheduler) PublishSessionResumed(sessionID, caseID string) {
	s.Publisher().PubEvent(sessionID, caseID, nil, events.SessionResumed())
}

// PublishUserInput 用户输入事件出口（SessionSvc 创建/注入时调用）：用户侧对话留痕——
// 时间线可见，且是下一轮跨轮历史（dialogueHistory）的数据源。queued=true 表示运行中
// 注入排队（本轮不消费）；takeover=true 表示接管注入（前端显示「接管中」，当前轮将以
// 本消息重启——ErrSteered 协作中止，见 HandleTask 收尾）。atts=随附附件元数据
// （批次八十三；nil=无附件），时间线芯片与历史附注共同数据源。author=人类发言人登录
// 身份（LoopForge 参与者/消息作者对齐；机器/匿名/未知为空，不外发）。
func (s *Scheduler) PublishUserInput(sessionID, caseID, text, author string, queued, takeover bool, atts []InputAttachment) {
	payload := map[string]any{"text": textutil.TruncEllipsis(text, CapUserInputEvent)}
	if author != "" {
		payload["author"] = textutil.TruncEllipsis(author, 64)
	}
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
