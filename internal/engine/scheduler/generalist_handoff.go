// generalist_handoff.go 通用轨→治理执行交接（批次二百零七，spec
// docs/superpowers/specs/2026-10-07-promotion-channel-generalexec-design.md §3.3 GE1 一期）：
// 通用轨的产物永远以「待确认件」形态存在——对话产草稿，人批才落地。用户在评估会话上
// 显式确认（「按建议执行」构式；前端报告卡「发起审批」按钮下发同源话术，漂移由 e2e
// GE 段拦截）后，已完成的评估报告（FinalReportJSON 机读底稿，批次一百三十七）作为
// artifacts 喂 planAndApprove 既有治理管线：heal-plan 方案 → change-control 风险评估
// （只升不降）→ 审批闸门 → 受审执行通道 executeAndVerify → 处置验证。
//
// 四笼子落位（spec §3.2）：变更面只经 heal-plan/受审执行原语，通用顾问本体保持只读
// （笼子1）；审批/凭据/审计与确定性轨同源——planAndApprove 是链 execute 节点共用的
// 唯一治理管线，不造第二条执行路径（笼子2）；本交接不新增工具授权面（笼子3）；
// 预算=方案 1+风险评估 1+执行步，无扇出（笼子4）。
package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// adviceHandoffPhrases 交接确认构式（代码钉死清单；写入侧幂——构式含「审批/执行」
// 处置词族，但本判定先于路由层消费：命中即确定性走交接，不再过软分诊）。
var adviceHandoffPhrases = []string{
	"按建议执行", "执行建议", "按方案执行", "发起审批", "提交审批", "确认执行",
}

// isAdviceHandoffConfirm 交接确认判定（大小写不敏感的包含匹配——构式为受控短语，
// 误触最坏情况=多走一轮带审批门的治理管线，人批兜底，安全侧成立）。
func isAdviceHandoffConfirm(input string) bool {
	lower := strings.ToLower(input)
	for _, p := range adviceHandoffPhrases {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// adviceHandoffBase 交接底稿：会话最新终报的机读形态（FinalReportJSON）。空/解析失败
// 返回 nil——调用方回落顾问追问（无评估底稿的「执行」措辞按普通追问处理，不炸会话）。
func (s *Scheduler) adviceHandoffBase(ctx context.Context, sessionID string) *protocol.Report {
	if s.d().DB == nil {
		return nil
	}
	fresh, err := repo.GetSession(ctx, s.d().DB, sessionID)
	if err != nil || fresh == nil || strings.TrimSpace(fresh.FinalReportJSON) == "" {
		return nil
	}
	var base protocol.Report
	if err := json.Unmarshal([]byte(fresh.FinalReportJSON), &base); err != nil {
		return nil
	}
	return &base
}

// generalistHandoff 交接执行：评估底稿作 artifacts 进 planAndApprove（唯一治理管线），
// 终局按 finalizeWithPlan 组装（合议位 nil=无合议，mergeJudge 空安全返回 plan 本体；
// base 的证据/足迹前序合并——评估证据不因交接丢失）。
func (s *Scheduler) generalistHandoff(ctx context.Context, sess *model.Session, input string, base *protocol.Report) (*protocol.Report, error) {
	if base == nil {
		return nil, fmt.Errorf("交接缺少评估底稿")
	}
	plan, err := s.planAndApprove(ctx, sess, input, []protocol.Report{*base})
	if err != nil {
		return nil, err
	}
	final := finalizeWithPlan(nil, plan, base, "generalist-handoff")
	// 底稿非空才到这；Symptom 缺失时以评估报告原文保真（交接不改写）。
	if strings.TrimSpace(final.Symptom) == "" {
		final.Symptom = base.Symptom
	}
	return final, nil
}

// adviceHandoffDecision 交接分诊（批次二百零七）：确认构式 + 最新环节是通用顾问 +
// 评估底稿在场三条件全齐才接管。**必须前置路由层**——构式含「执行/审批」处置词族，
// 软分诊的硬规则会把它劫去直派执行面，交接就永远到不了治理管线（判定次序即正确性）。
// 未接管返回零值 Decision，调用方照常走 modeDecision/routeInput。
func (s *Scheduler) adviceHandoffDecision(ctx context.Context, sess *model.Session, input string) Decision {
	if !isAdviceHandoffConfirm(input) || !s.lastStepIsGeneralist(ctx, sess.SessionID) {
		return Decision{}
	}
	if s.adviceHandoffBase(ctx, sess.SessionID) == nil {
		return Decision{}
	}
	return Decision{Priority: "mode", Target: TargetGeneralist, Source: "handoff",
		Reason: "评估建议交接：显式确认进入治理审批管线（方案→审批→受审执行）",
		Trace:  []TraceNode{{Layer: "mode", Label: "建议交接", Detail: "通用轨显式确认，评估底稿在场，进唯一治理管线"}}}
}

// lastStepIsGeneralist 最新环节是否通用顾问（交接只发生在评估会话上——故障链/巡检
// 会话的同字面输入照走原路由，零漂移）。
func (s *Scheduler) lastStepIsGeneralist(ctx context.Context, sessionID string) bool {
	if s.d().DB == nil {
		return false
	}
	steps, err := repo.ListStepsBySession(ctx, s.d().DB, sessionID)
	if err != nil || len(steps) == 0 {
		return false
	}
	return steps[len(steps)-1].AgentSlug == TargetGeneralist
}
