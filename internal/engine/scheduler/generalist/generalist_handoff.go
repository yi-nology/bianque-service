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
package generalist

import (
	"context"
	"encoding/json"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// adviceHandoffPhrases 交接确认构式（代码钉死清单；写入侧幂——构式含「审批/执行」
// 处置词族，但本判定先于路由层消费：命中即确定性走交接，不再过软分诊）。
// 「按计划执行」=批次二百五十 plan 档执行出口构式。
var adviceHandoffPhrases = []string{
	"按建议执行", "执行建议", "按方案执行", "按计划执行", "发起审批", "提交审批", "确认执行",
}

// IsAdviceHandoffConfirm 交接确认判定（大小写不敏感的包含匹配——构式为受控短语，
// 误触最坏情况=多走一轮带审批门的治理管线，人批兜底，安全侧成立）。
func IsAdviceHandoffConfirm(input string) bool {
	lower := strings.ToLower(input)
	for _, p := range adviceHandoffPhrases {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// AdviceHandoffBase 交接底稿：会话最新终报的机读形态（FinalReportJSON）。空/解析失败
// 返回 nil——调用方回落顾问追问（无评估底稿的「执行」措辞按普通追问处理，不炸会话）。
func (g *Generalist) AdviceHandoffBase(ctx context.Context, sessionID string) *protocol.Report {
	if g.Deps().DB == nil {
		return nil
	}
	fresh, err := repo.GetSession(ctx, g.Deps().DB, sessionID)
	if err != nil || fresh == nil || strings.TrimSpace(fresh.FinalReportJSON) == "" {
		return nil
	}
	var base protocol.Report
	if err := json.Unmarshal([]byte(fresh.FinalReportJSON), &base); err != nil {
		return nil
	}
	return &base
}

// GeneralistHandoff 交接执行：评估底稿作 artifacts 进 planAndApprove（唯一治理管线），
// 终局按 adjudicate.FinalizeWithPlan 组装（合议位 nil=无合议，mergeJudge 空安全返回 plan 本体；
// base 的证据/足迹前序合并——评估证据不因交接丢失）。
func (g *Generalist) GeneralistHandoff(ctx context.Context, sess *model.Session, input string, base *protocol.Report) (*protocol.Report, error) {
	if base == nil {
		return nil, ekiterrors.New("交接缺少评估底稿")
	}
	// plan 档执行出口（批次二百五十，spec dialog-zcode-alignment §1）：确认构式进场=对
	// plan 档已认可方案补兑现执行，先切回 confirm 再提审（详见 SwitchPlanToConfirm）。
	if err := g.SwitchPlanToConfirm(ctx, sess); err != nil {
		return nil, err
	}
	plan, err := g.Planner().PlanAndApprove(ctx, sess, input, []protocol.Report{*base})
	if err != nil {
		return nil, err
	}
	final := adjudicate.FinalizeWithPlan(nil, plan, base, "generalist-handoff")
	// 底稿非空才到这；Symptom 缺失时以评估报告原文保真（交接不改写）。
	if strings.TrimSpace(final.Symptom) == "" {
		final.Symptom = base.Symptom
	}
	return final, nil
}

// SwitchPlanToConfirm plan 档执行出口的切档（批次二百五十）：plan 档提审只认可不执行
// （finalizePlanOnly 既有语义），若确认构式在同轮仍以 plan 档提审，afterSubmit 会再次
// 落回「认可不执行」——因此交接进场先把会话切回 confirm 再进治理管线。服务端单点切换：
// 客户端「先切档后发构式」会令交接判据（PolicyMode==plan）失效，双写时序风险同
// 「判定次序即正确性」教训在案。只向 confirm 回落属安全方向，审批分离钳制不触；
// L4/灾难命令黑名单任何档不豁免为既有法律。非 plan 档幂等直返。
func (g *Generalist) SwitchPlanToConfirm(ctx context.Context, sess *model.Session) error {
	if policy.Normalize(sess.PolicyMode) != policy.ModePlan {
		return nil
	}
	if err := repo.SetSessionPolicyMode(ctx, g.Deps().DB, sess.SessionID, string(policy.ModeConfirm)); err != nil {
		return ekiterrors.Wrap(err, "plan 档切回 confirm 失败")
	}
	sess.PolicyMode = string(policy.ModeConfirm)
	g.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventOperationAudited, "info", map[string]any{
		"op_type": "policy_mode_switch", "from": "plan", "to": "confirm", "reason": "plan_handoff",
	})
	return nil
}

// AdviceHandoffDecision 交接分诊（批次二百零七）：确认构式 + （最新环节是通用顾问 或
// plan 档执行出口〔批次二百五十〕）+ 评估底稿在场才接管。**必须前置路由层**——构式含
// 「执行/审批」处置词族，软分诊的硬规则会把它劫去直派执行面，交接就永远到不了治理管线
// （判定次序即正确性）。plan 档判据=获批方案即底稿本体（finalizePlanOnly 收尾的终报），
// 通用顾问会话维持原判据。未接管返回零值 contract.Decision，调用方照常走 modeDecision/routeInput。
func (g *Generalist) AdviceHandoffDecision(ctx context.Context, sess *model.Session, input string) contract.Decision {
	if !IsAdviceHandoffConfirm(input) {
		return contract.Decision{}
	}
	generalist := g.LastStepIsGeneralist(ctx, sess.SessionID)
	if !generalist && policy.Normalize(sess.PolicyMode) != policy.ModePlan {
		return contract.Decision{}
	}
	if g.AdviceHandoffBase(ctx, sess.SessionID) == nil {
		return contract.Decision{}
	}
	label, detail := "建议交接", "通用轨显式确认，评估底稿在场，进唯一治理管线"
	if !generalist {
		label = "计划执行交接"
		detail = "plan 档已认可方案底稿在场，切回执行档后进唯一治理管线（认可已发生，本轮补兑现执行）"
	}
	return contract.Decision{Priority: "mode", Target: intent.TargetGeneralist, Source: "handoff",
		Reason: "评估建议交接：显式确认进入治理审批管线（方案→审批→受审执行）",
		Trace:  []contract.TraceNode{{Layer: "mode", Label: label, Detail: detail}}}
}

// LastStepIsGeneralist 最新环节是否通用顾问（交接只发生在评估会话上——故障链/巡检
// 会话的同字面输入照走原路由，零漂移）。
func (g *Generalist) LastStepIsGeneralist(ctx context.Context, sessionID string) bool {
	if g.Deps().DB == nil {
		return false
	}
	steps, err := repo.ListStepsBySession(ctx, g.Deps().DB, sessionID)
	if err != nil || len(steps) == 0 {
		return false
	}
	return steps[len(steps)-1].AgentSlug == intent.TargetGeneralist
}
