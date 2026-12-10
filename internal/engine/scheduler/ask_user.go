package scheduler

// ask_user 通用提问卡（批次二百五十一，spec 2026-10-09-dialog-zcode-alignment §2）：
// 运行中专家向用户发起结构化提问并挂起——审批闸同管道（ApprovalSvc 行 + AwaitDecision
// + sweep 双保险），挂起态复用 waiting_approval：事件静默看门狗豁免、待响应卡族折叠
// 保护与定位闪烁全部免费继承（批 211 与批次二百一十五在案机件）。
// 与 ZCode 的关键差异（spec §6「提问无限等待不做」）：提问窗缺省 5m——轮内等待受
// 单轮预算钳制，超窗/拒答不炸轮次，工具面携「按声明假设继续」指令返回。
// 决策通道复用 /approvals/:id/decide（note=答案），handler 按 request_type 分族收口
// 决策权=会话属主或 admin（ask_user 行提审人恒空，非提问发起方）。

import (
	"context"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// askUserMaxOptions 选项硬上限（ZCode 2~4 选项的使用纪律归提示词，6 为结构防刷屏；
// 超出截断不报错——最坏形态=用户看不见第 7 选项，问题照答）。
const askUserMaxOptions = 6

// AskUserFn 工具执行缝（组合根注入；返回值=答案文本与结局 answered|declined|timeout|cancelled）。
type AskUserFn = func(ctx context.Context, sessionID, question, assumption string, options []string) (answer, outcome string, err error)

// AskUserBySession 引擎侧提问挂起：载荷落审批行→事件发布（approval_requested 分族
// request_type=ask_user，前端 QuestionCard 据此渲染）→waiting_approval 挂起→决策
// 终态映射回答案/结局。会话不存在/闸门未装=报错（工具面 fail 回包，LLM 可读）。
func (s *Scheduler) AskUserBySession(ctx context.Context, sessionID, question, assumption string, options []string) (string, string, error) {
	if s.d().Gate == nil {
		return "", "", ekiterrors.New("审批闸门未装配，提问不可挂起")
	}
	question = strings.TrimSpace(question)
	if question == "" {
		return "", "", ekiterrors.New("question 不能为空")
	}
	if len(options) > askUserMaxOptions {
		options = options[:askUserMaxOptions]
	}
	sess, err := repo.GetSession(ctx, s.d().DB, sessionID)
	if err != nil {
		return "", "", ekiterrors.Wrapf(err, "提问无法归属会话 %s", sessionID)
	}
	approvalID, err := s.d().Gate.AskUserSubmit(ctx, sess, 0, question, options, strings.TrimSpace(assumption))
	if err != nil {
		return "", "", err
	}
	// 进入等待审批态：迁移写**判返回值**（此前丢弃 ⇒「写不进去」与「他方已处理」
	// 都无声）。失败不阻断本轮（提问单已提交，答复仍会回来），但必须留痕 + 计数：
	// 会话留在 running ⇒ 等待期在控制台显 running，且恢复循环的 waiting_approval
	// 扫描扫不到它。
	if ok, werr := repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, model.SessionRunning, model.SessionWaitingApproval); werr != nil {
		s.logf("提问挂起：进入等待审批态失败 session=%s approval=%s: %v", sess.SessionID, approvalID, werr)
		metrics.ObserveSessionStatusWriteFailure(model.SessionRunning, model.SessionWaitingApproval)
	} else if !ok {
		s.logWarn("提问挂起：进入等待审批态零行 session=%s approval=%s（他方已处理：并发取消/超时）", sess.SessionID, approvalID)
	}
	s.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventApprovalRequested, "info", map[string]any{
		"approval_id": approvalID, "risk_level": 1, "request_type": model.RequestTypeAskUser, "host": sess.Host,
	})
	status, _, note, err := s.d().Gate.AwaitDecision(ctx, approvalID)
	// 回迁运行态：判返回值 + 留痕（此前丢弃 ⇒ 会话可能永久滞留在 waiting_approval：
	// 终态写只认 running 起点 ⇒ 会话永不入终态，且恢复循环对它无能为力）。
	//
	// **刻意用编排 ctx 而非脱离 ctx**：取消路径的时序是「先发协作信号（编排 ctx 中止）
	// → 再条件迁移 waiting_approval → cancelled」（service/session Cancel）。回迁若用
	// 脱离 ctx，就**可能**在取消 API 落库前把会话改回 running ⇒ 取消 API 的条件迁移零行 ⇒
	// 用户侧看到「请重试取消」。此处的 ctx 连坐是**设计的一部分**，不是疏漏。
	if ok, werr := repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning); werr != nil {
		s.logf("提问答复后回迁运行态失败 session=%s approval=%s: %v", sess.SessionID, approvalID, werr)
		metrics.ObserveSessionStatusWriteFailure(model.SessionWaitingApproval, model.SessionRunning)
	} else if !ok {
		s.logWarn("提问答复后回迁运行态零行 session=%s approval=%s（他方已处理：并发取消/超时）", sess.SessionID, approvalID)
	}
	if err != nil {
		return "", "", err
	}
	switch status {
	case model.ApprovalApproved:
		return strings.TrimSpace(note), "answered", nil
	case model.ApprovalRejected:
		return "", "declined", nil
	case model.ApprovalExpired:
		return "", "timeout", nil
	default: // cancelled（用户取消会话等）
		return "", "cancelled", nil
	}
}
