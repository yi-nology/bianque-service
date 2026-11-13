package verify

// 会话目标驻留 + judge 完成验证器（spec 2026-09-21-conversation-uplift P3-1/P3-2，
// 对标 ZCode goal-continuation）：目标挂会话（bq_session_target），turn 成功收尾且队列
// 空时由 judge（无工具派发权限的裁决角色）验证目标是否达成——passed 即完成收敛；
// 未达成且续跑预算未尽则注入合成续跑消息开新轮。防无限循环 = 验证器（passed/无下一步
// 即停）+ MaxAutoContinues/SessionTokenBudget 预算闸（与排队续跑共用同一计数），不设
// 硬性迭代上限。验证器自身失败 fail-safe：不续跑不判完成，目标保持 active 留给下一轮。

import (
	"context"
	"fmt"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"

	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/agent-harness/eventbus"
	"github.com/yi-nology/agent-harness/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// goalNextActionMarker 验证器「下一步」在报告 summary 中的标记（LLM 按协议输出 summary，
// 下一步建议以该前缀行附在尾部；解析取其后的首行）。
const goalNextActionMarker = "下一步建议："

// goalVerifyInstruction 目标完成验证指令。首缀【目标核验】是 mock 分派嗅探标记
// （llm/mock.go），不得改动字面。验证器与结论合议同一角色（workflow/verdict-judge），
// 但只读裁决不派工具（verdict-judge dispatch_allow=[] 天然无下游）。
func goalVerifyInstruction(objective, report string) string {
	return fmt.Sprintf(`【目标核验】判断以下会话目标是否已经达成。只依据最终报告中的证据裁决，不重新诊断、不采集新数据。输出统一报告 JSON：已达成 → confidence=high 且 summary 首行写「目标已达成」；未达成 → confidence=low 且 summary 首行写「目标未达成」，并在 summary 尾部附一行「%s<具体下一步>」。
会话目标：%s
最终报告：
%s`, goalNextActionMarker, objective, textutil.TruncEllipsis(report, contract.CapVerifyReport))
}

// verifyGoal 目标完成验证（P3-2）：以 judge 角色跑一个只读核验环节（步骤留痕可回放，
// 用量照常归因）。返回 (passed, nextAction)。任何失败按 fail-safe 处理：返回 passed=false
// 且 continueable=false——调用方不续跑、不判完成，目标保持 active。
func (v *Verifier) verifyGoal(ctx context.Context, sess *model.Session, tgt *model.SessionTarget, finalReport string, seq int) (passed, continueable bool, nextAction string) {
	instruction := goalVerifyInstruction(tgt.Objective, strings.TrimSpace(finalReport))
	_, rep, err := v.Flow().RunAgentStep(ctx, sess, nil, seq, "ops-scheduler", adjudicate.JudgeSlug, "readonly",
		instruction, 1, nil)
	if err != nil || rep == nil {
		v.LogWarn("session=%s 目标核验环节失败（fail-safe：不续跑不判完成）: %v", sess.SessionID, err)
		return false, false, ""
	}
	conclusion := strings.TrimSpace(rep.Conclusion)
	passed = strings.HasPrefix(conclusion, "目标已达成") ||
		(conclusion == "" && rep.Confidence == protocol.ConfidenceHigh)
	nextAction = extractNextAction(rep.Summary)
	v.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventGoalVerified, "info", map[string]any{
		"goal_id": tgt.ID, "iteration": tgt.Iteration, "passed": passed,
		"next_action": nextAction, "confidence": rep.Confidence,
	})
	return passed, true, nextAction
}

// extractNextAction 从验证器 summary 提取「下一步建议」行。
func extractNextAction(summary string) string {
	for _, line := range strings.Split(summary, "\n") {
		if i := strings.Index(line, goalNextActionMarker); i >= 0 {
			return textutil.TruncEllipsis(strings.TrimSpace(line[i+len(goalNextActionMarker):]), 512)
		}
	}
	return ""
}

// goalContinuationPrompt 合成续跑消息（对标 goal-continuation 的 model-only 提示，取
// 扁鹊形态）：目标 + 验证器下一步 + 预算块 + 防重复纪律。该文本作为排队条目被下一轮
// 认领消费——经正常路由管线（目标原文保留真实路由关键词；绑定专家的会话走粘性直派）。
func (v *Verifier) GoalContinuationPrompt(tgt *model.SessionTarget, sess *model.Session) string {
	var b strings.Builder
	b.WriteString("【目标续跑】当前会话绑定了长期目标且尚未达成，请继续推进（本条为系统合成消息）。\n")
	b.WriteString("【目标】" + strings.TrimSpace(tgt.Objective) + "\n")
	if tgt.NextAction != "" {
		b.WriteString("【下一步】" + tgt.NextAction + "\n")
	}
	fmt.Fprintf(&b, "【预算】已自动续跑 %d 轮；会话累计 token %d（prompt %d / completion %d）。\n",
		tgt.Iteration+1, sess.PromptTokens+sess.CompletionTokens, sess.PromptTokens, sess.CompletionTokens)
	b.WriteString("避免重复已完成的工作；依据上一轮结论（见历史对话）直接推进；目标达成后直接给出最终结论。")
	return b.String()
}

// tryGoalContinuation 目标续跑判定（HandleTask 成功收尾段调用，队列空的分支）：
// 无 active 目标 → (false, nil) 走正常收尾；验证通过 → 目标 completed 并走正常收尾；
// 未达成且预算未尽 → 注入合成续跑消息、迁移回 created（由调用方返回 created 续跑）；
// 预算尽 → 目标 paused + needs_review 收敛；验证器失败 → 目标保持 active 走正常收尾。
// 返回 handled=true 时调用方直接采信返回值结束本轮。
func (v *Verifier) TryGoalContinuation(ctx context.Context, db *gorm.DB, sess *model.Session,
	orchestraCtx context.Context, finalReport string, seq int) (string, bool, error) {
	tgt, err := repo.GetActiveTarget(ctx, db, sess.SessionID)
	if err != nil {
		v.Logf("session=%s 目标读取失败（按无目标收尾）: %v", sess.SessionID, err)
		return "", false, nil
	}
	if tgt == nil {
		return "", false, nil
	}
	passed, continueable, nextAction := v.verifyGoal(orchestraCtx, sess, tgt, finalReport, seq)
	if passed {
		_, _ = repo.TransitionSessionTarget(ctx, db, tgt.ID, repo.TargetActive, repo.TargetCompleted, 0, "", "passed")
		v.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventGoalCompleted, "info", map[string]any{
			"goal_id": tgt.ID, "iteration": tgt.Iteration,
		})
		return "", false, nil
	}
	if !continueable {
		return "", false, nil
	}
	if reason, ok := v.Queue().BudgetState(sess); !ok {
		// 预算尽：目标暂停（保留进度，注入新输入时由用户显式重设或取消）+ needs_review 收敛。
		_, _ = repo.TransitionSessionTarget(ctx, db, tgt.ID, repo.TargetActive, repo.TargetPaused, 0, nextAction, "failed")
		st, ferr := v.Queue().FinalizeBudgetExhausted(ctx, db, sess, nil, reason)
		return st, true, ferr
	}
	// Supervisor-lite（专家调度设计 2026-09-24 阶段二，conf scheduler.supervisor_enabled
	// 总门）：续跑决策交 LLM 调度员四选一；失败/未启用 fail-open 按存量规则续跑。
	if v.Deps().SupervisorEnabled {
		d := v.Clarifier().SupervisorDecide(ctx, sess, tgt, finalReport)
		v.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventIntentRouted, "info",
			map[string]any{"target": "supervisor", "reason": "调度员决策：" + d.Action + "（" + d.Reason + "）",
				"source": "supervisor", "supervisor_action": d.Action, "supervisor_target": d.Target})
		switch d.Action {
		case "finish":
			// 建议结束：目标暂停（保留进度）+ needs_review 收敛（人工可注新输入重启）。
			_, _ = repo.TransitionSessionTarget(ctx, db, tgt.ID, repo.TargetActive, repo.TargetPaused, 0, "supervisor:"+d.Reason, "failed")
			st, ferr := v.Queue().FinalizeBudgetExhausted(ctx, db, sess, nil, "调度员建议结束："+d.Reason)
			return st, true, ferr
		case "escalate":
			// 升级人工复核：目标暂停 + needs_review（人工看结论后注新输入或取消目标）。
			_, _ = repo.TransitionSessionTarget(ctx, db, tgt.ID, repo.TargetActive, repo.TargetPaused, 0, "supervisor:"+d.Reason, "failed")
			st, ferr := v.Queue().FinalizeBudgetExhausted(ctx, db, sess, nil, "调度员升级人工复核："+d.Reason)
			return st, true, ferr
		case "reassign":
			// 改派：绑定调度员指定的专家，续跑消息带理由（下一轮粘性直派新专家）。
			if err := repo.SetSessionPinned(ctx, db, sess.SessionID, d.Target); err != nil {
				v.Logf("session=%s 调度员改派落库失败（按原路线续跑）: %v", sess.SessionID, err)
			} else {
				nextAction = "调度员改派 → " + d.Target + "：" + d.Reason
			}
		}
	}
	// 未达成 + 预算未尽：轮次推进 + 合成续跑消息 + 回 created。
	if ok, err := repo.TransitionSessionTarget(ctx, db, tgt.ID, repo.TargetActive, repo.TargetActive, 1, nextAction, "failed"); err != nil || !ok {
		v.Logf("session=%s 目标轮次推进失败（按无目标收尾）: %v", sess.SessionID, err)
		return "", false, nil
	}
	text := v.GoalContinuationPrompt(tgt, sess)
	if err := repo.AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: sess.SessionID, Content: text}); err != nil {
		v.Logf("session=%s 续跑消息入队失败（按无目标收尾）: %v", sess.SessionID, err)
		return "", false, nil
	}
	v.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventUserInput, "info", map[string]any{
		"text": textutil.TruncEllipsis(text, contract.CapUserInputEvent), "goal_continuation": true,
		"iteration": tgt.Iteration + 1,
	})
	if okM, _ := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionRunning, model.SessionCreated); !okM {
		return "", false, nil
	}
	if err := repo.AddSessionAutoContinues(ctx, db, sess.SessionID, 1); err != nil {
		v.Logf("session=%s 续跑计数累加失败: %v", sess.SessionID, err)
	}
	v.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info", map[string]any{
		"status": model.SessionSucceeded, "continued": true, "goal_continuation": true,
		"continuation_round": sess.AutoContinues + 1, "max_auto_continues": v.Deps().MaxAutoContinues,
	})
	return model.SessionCreated, true, nil
}
