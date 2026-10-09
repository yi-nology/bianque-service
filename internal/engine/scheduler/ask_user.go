package scheduler

// ask_user 通用提问卡（批次二百五十一，spec 2026-10-09-dialog-zcode-alignment §2）：
// 运行中专家向用户发起结构化提问并挂起——审批闸同管道（ApprovalSvc 行 + AwaitDecision
// + sweep 双保险），挂起态复用 waiting_approval：事件静默看门狗豁免、待响应卡族折叠
// 保护与定位闪烁全部免费继承（批 211/215 在案机件）。
// 与 ZCode 的关键差异（spec §6「提问无限等待不做」）：提问窗缺省 5m——轮内等待受
// 单轮预算钳制，超窗/拒答不炸轮次，工具面携「按声明假设继续」指令返回。
// 决策通道复用 /approvals/:id/decide（note=答案），handler 按 request_type 分族收口
// 决策权=会话属主或 admin（ask_user 行提审人恒空，非提问发起方）。

import (
	"context"
	"fmt"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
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
		return "", "", fmt.Errorf("审批闸门未装配，提问不可挂起")
	}
	question = strings.TrimSpace(question)
	if question == "" {
		return "", "", fmt.Errorf("question 不能为空")
	}
	if len(options) > askUserMaxOptions {
		options = options[:askUserMaxOptions]
	}
	sess, err := repo.GetSession(ctx, s.d().DB, sessionID)
	if err != nil {
		return "", "", fmt.Errorf("提问无法归属会话 %s: %w", sessionID, err)
	}
	approvalID, err := s.d().Gate.AskUserSubmit(ctx, sess, 0, question, options, strings.TrimSpace(assumption))
	if err != nil {
		return "", "", err
	}
	_, _ = repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, model.SessionRunning, model.SessionWaitingApproval)
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventApprovalRequested, "info", map[string]any{
		"approval_id": approvalID, "risk_level": 1, "request_type": model.RequestTypeAskUser, "host": sess.Host,
	})
	status, _, note, err := s.d().Gate.AwaitDecision(ctx, approvalID)
	_, _ = repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning)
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
