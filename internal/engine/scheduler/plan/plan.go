package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	rpt "git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/report"
	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/executors"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/toolgate/policy"
	"github.com/oekit/pkg/encoding"
	"github.com/oekit/pkg/timex"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// 治理闭环：方案 → 独立风险评估 → 审批闸门 → 一次性凭据执行 → 处置验证。

// 治理闭环子结构（god object 分解 · 第 13 簇：planner 7 方法）。
//
// plan.go 七方法自成一条闭环：提请审批（MaybeSubmitDirectPlan / SubmitForApproval）、
// 风险评估与闸门（RunApprovalGate）、执行（buildExecutor / ExecuteAndVerify）、
// 只出计划收尾（FinalizePlanOnly）、会话授权额度核销（ConsumeSessionGrant）。
// 簇外依赖只有 6 个（d / flow / logf / pub / pubStepFinished / publisher / verify），
// 其中 verify 是 verifier 子结构——本簇的「验证」端全部委托出去。
// Core 治理闭环面向宿主的最小索取面。
//
// 编排引擎只经 contract.Flow 窄接口取（不引具体类型，否则本包与编排簇成环）；
// 后验校验只经 contract.Verifier 窄接口取（同理）。
type Core interface {
	contract.PublisherAware
	// Flow 编排引擎面（方案/风险评估环节要跑 agent）。
	Flow() contract.Flow
	// Verifier 后验校验面（编目变更落库）。
	Verifier() contract.Verifier
}

type Planner struct{ Core }

func New(c Core) *Planner { return &Planner{Core: c} }

// normalizedRequestType 提审 request_type 归一（批次六百三十五实弹）：
// 报告 request_type 缺失时按 recommendation.action 推导，最终缺省 "plan"
// （与 MaybeSubmitDirectPlan 既有缺省同口径）。返回来源用于留痕——
// 「模型漏填字段」不得静默：上游 approval.Submit 只校验非空，空值会
// 以「case_id/request_type 不能为空」400 打死整个 turn（实弹
// sess-1120-vc2ezmxx：kylin-insight-ai 巡检报告缺该字段且
// requires_approval=true ⇒ 提审 400 ⇒ 会话 failed、审批环节永挂）。
//
// action 词表见 runner defensePrompt：kill_and_restart|tune|none。
func normalizedRequestType(plan *protocol.Report) (string, string) {
	if plan == nil {
		return "plan", "default"
	}
	if rt := strings.TrimSpace(plan.RequestType); rt != "" {
		return rt, "report"
	}
	if plan.Recommendation != nil {
		switch strings.ToLower(strings.TrimSpace(plan.Recommendation.Action)) {
		case "tune", "kill_and_restart":
			return "tune", "action"
		case "none":
			return "diagnosis", "action"
		}
	}
	return "plan", "default"
}

// normalizePlanRequestType 归一并**回写**（提审 400 残余缺口实弹 sess-1126-vdr34ukn）：
// normalizedRequestType 只算不写——Gate.Submit 的审批单取 plan.RequestType
// （approval_svc.Submit 只读报告字段），归一值进 spec 不进方案 ⇒ 模型漏填时空值
// 照样以「会话/方案类型不能为空」400 打死整轮。回写后提审单/方案 JSON/审计三处同源；
// 报告已填值不动（report 来源语义原样）。
func normalizePlanRequestType(plan *protocol.Report) (string, string) {
	rt, src := normalizedRequestType(plan)
	if plan != nil && strings.TrimSpace(plan.RequestType) == "" {
		plan.RequestType = rt
	}
	return rt, src
}

// MaybeSubmitDirectPlan 直派审批提请（批次一百七十七，一百五十一挂账 (a) 案落地）：
// 直派/粘性专家产出 requires_approval 方案时提请真实审批——此前直派流从不发
// approval_requested，报告写「待审批确认后执行」但审批单不存在（用户实弹
// sess-1006-gdb77pqb 分享页「让审批但没有审批弹窗」）。复用 RunApprovalGate 唯一
// 治理管线（change-control 风险评估/策略代批/会话授权全继承）：RequiresExecution
// 方案获批走 ExecuteAndVerify 兑现「审批后执行」，只读建议方案获批按 FinalizePlanOnly
// 收尾（批准=认可方案，执行留人工）；plan 档获批另读 execute 意图投影（批F1）——
// 命中即原地兑现执行，未命中保持 FinalizePlanOnly。
// 驳回修订（批F1）：复用 PlanAndApprove 既有 reviseNote 循环形态——拒绝后带驳回
// 意见重跑一轮直派专家修订重提（上限 1 次防打转，plan_hash 与驳回版本一致即拒提），
// 二次拒绝按现状收口（方案报告保留，会话照常收尾，不无限循环）。
func (p *Planner) MaybeSubmitDirectPlan(ctx context.Context, sess *model.Session, target string, final *protocol.Report) (*protocol.Report, error) {
	// 作用域收窄（一百五十一 (a) 案原意=直派 approval_subject 专家）：仅产出恒
	// pending_approval 的执行类专家（heal-plan/change-control 族）提请真实审批——
	// 只读诊断专家（k8s-health/security-assistant 等）的 requires_approval 文案是
	// 建议性输出，保持「报告=建议」语义（A103 实弹：security-assistant 直派会话被
	// 误挂等待审批，终态断言红）。
	if def, ok := p.Deps().Reg.Get(target); !ok || !def.ApprovalSubject {
		return final, nil
	}
	if final == nil || final.Recommendation == nil ||
		final.Recommendation.Action == protocol.ActionNone || !final.Recommendation.RequiresApproval {
		return final, nil
	}
	const maxAttempts = 2
	mode := policy.Normalize(sess.PolicyMode)
	reviseNote := ""
	plan := final
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		var expert *model.CaseStep
		if attempt == 1 {
			steps, err := repo.ListStepsBySession(ctx, p.Deps().DB, sess.SessionID)
			if err != nil {
				return nil, err
			}
			if len(steps) == 0 {
				return final, nil // 无环节可挂靠（防御：直派流必有余步），按原报告收口
			}
			expert = &steps[len(steps)-1] // 直派专家环节（seq 最大者=刚落库的报告载体）
		} else {
			// 修订重提（批F1）：带驳回意见重跑直派专家一轮（挂会话最新环节之后）。
			revised, rerr := p.reviseDirectPlan(ctx, sess, target, plan, reviseNote)
			if rerr != nil {
				// 修订是增益面：环节失败不炸整轮，按原报告收口（直派驳回收口既有兜底）。
				// 内部已有细粒度 LogWarn，这里补记驳回意见上下文便于排障对账。
				p.LogWarn("直派修订重提失败（按原报告收口）: session=%s revise_note=%q err=%v", sess.SessionID, reviseNote, rerr)
				return final, nil
			}
			plan = revised
			if plan.Recommendation == nil || plan.Recommendation.Action == protocol.ActionNone || !plan.Recommendation.RequiresApproval {
				return plan, nil // 修订后权衡无需执行/无需审批
			}
			// 防原样重提（与 PlanAndApprove 同规）：修订版哈希与已驳回版本一致即拒。
			dup, err := p.Deps().Gate.HasSamePlanHash(ctx, sess.CaseID, planHash(plan))
			if err == nil && dup {
				return nil, ekiterrors.New("修订方案与驳回版本相同（plan_hash 一致），拒绝重提")
			}
			steps, err := repo.ListStepsBySession(ctx, p.Deps().DB, sess.SessionID)
			if err != nil {
				return nil, err
			}
			if len(steps) == 0 {
				return plan, nil
			}
			expert = &steps[len(steps)-1]
		}
		if plan.Recommendation.ChangeRef != "" {
			if err := p.Verifier().ApplyCuratedChange(plan); err != nil {
				return nil, err
			}
		} else if p.Deps().CuratedOnly && plan.Recommendation.RequiresExecution {
			return nil, ekiterrors.New("本站点已开启 approval.curated_only：执行类方案必须引用已装包的编目变更块（recommendation.change_ref），自由 steps 处方拒绝提审")
		}
		if dangerous := executors.ScreenSteps(plan.Recommendation.Steps.Std()); len(dangerous) > 0 {
			return nil, ekiterrors.Newf("方案包含被禁止的命令，已在提交审批前拦截: %v", dangerous)
		}
		// 执行内核必拒形态（$()/反引号）同闸前置：直派路径无重写循环，如实拦截
		// （放行=过审批后死在执行，白费审批且会话失败收敛，见 ScreenKernelForms 注）。
		// 闸条件镜像本路径真实执行分支（下方 !RequiresExecution || ModePlan → 只收尾
		// 不执行）——不会进执行内核的方案不受筛（人工执行 $() 无害）。
		if plan.Recommendation.RequiresExecution && mode != policy.ModePlan {
			if bad := executors.ScreenKernelForms(plan.Recommendation.Steps.Std()); len(bad) > 0 {
				return nil, ekiterrors.Newf("方案包含执行内核必拒的命令替换形态，已在提交审批前拦截: %v", bad)
			}
		}
		if plan.Recommendation.RequiresExecution && strings.TrimSpace(sess.Host) == "" {
			requiresHost := true
			if ref := plan.Recommendation.ChangeRef; ref != "" {
				if def, ok := p.Deps().Reg.Change(ref); ok && def.Kind == agents.ChangeKindMCPTool {
					// mcp_tool 无 host 语义：审批后由平台代调包声明写工具。
					requiresHost = false
				}
			}
			if requiresHost {
				return nil, ekiterrors.New("会话未指定目标主机，拒绝提交执行类方案（防止命令静默落在服务本机）；请重新发起并填写目标主机")
			}
		}
		base := expert.Seq
		reqType, reqTypeSource := normalizePlanRequestType(plan)
		if reqTypeSource != "report" {
			p.LogWarn("直派方案报告缺 request_type，已归一 session=%s request_type=%s source=%s", sess.SessionID, reqType, reqTypeSource)
		}
		// ① change-control 独立风险评估（只升不降，与 PlanAndApprove 同规）。
		_, ccReport, ccErr := p.Flow().RunAgentStep(ctx, sess, &expert.ID, base+1, "ops-scheduler",
			agents.ChangeControlSlug, "readonly", "对方案做独立风险评估（等级/影响面/失败概率/回退完整性）", 1, []protocol.Report{*plan})
		if ccErr != nil || ccReport == nil {
			return nil, ekiterrors.Newf("风险评估环节失败: %v", ccErr)
		}
		llmRisk := rpt.RiskFromText(ccReport.Risk)
		if engineBase := rpt.RiskLevel(plan); engineBase > llmRisk {
			llmRisk = engineBase
		}
		if plan.Recommendation.CuratedRisk > llmRisk {
			llmRisk = plan.Recommendation.CuratedRisk
		}
		llmAssessment, _ := json.Marshal(ccReport)
		// ② 审批闸门：策略代批/会话授权 afterSubmit 与 PlanAndApprove 同一语义。
		apStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
			ParentStepID: &expert.ID, Seq: base + 2, AgentSlug: agents.ChangeControlSlug,
			StepType: "approval", Depth: 1, Status: contract.StepCreated}
		out, err := p.RunApprovalGate(ctx, sess, contract.ApprovalGateSpec{
			Step: apStep, Slug: agents.ChangeControlSlug, Plan: plan, Risk: llmRisk,
			Assessment: llmAssessment, RequestType: reqType,
			AfterSubmit: func(approvalID string) {
				dec := p.Publisher().Gate().Decide(ctx, policy.Op{Type: policy.OpPlanSubmit, Mode: mode, Risk: llmRisk})
				p.Publisher().Pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventOperationAudited, "info", map[string]any{
					"op_type": "plan_submit", "mode": string(mode), "verdict": string(dec.Verdict),
					"decider": string(dec.Decider), "rule_id": dec.RuleID, "reason": dec.Reason,
					"risk_level": llmRisk, "request_type": reqType,
				})
				if dec.Verdict == policy.VerdictAuto {
					if ok, derr := p.Deps().Gate.DecideSystem(ctx, approvalID, model.ApprovalApproved, dec.Reason); derr != nil || !ok {
						p.Logf("策略代批未落（回退人工审批）: approval=%s ok=%v err=%v", approvalID, ok, derr)
					}
				} else {
					p.ConsumeSessionGrant(ctx, sess, approvalID, reqType, llmRisk)
				}
			},
		})
		if err != nil {
			return nil, err
		}
		switch out.Status {
		case model.ApprovalApproved:
			if !plan.Recommendation.RequiresExecution ||
				(mode == policy.ModePlan && !planExecuteRequested(ctx, p.Deps().DB, sess.SessionID, out.ApprovalID)) {
				// 只读建议方案/计划模式无 execute 意图：批准=认可方案不执行（exec token 不消费）。
				// 批F1：plan 档 + execute 意图命中 → 走下方执行分支（方案先出后批的原地兑现）。
				return p.FinalizePlanOnly(plan), nil
			}
			return p.ExecuteAndVerify(ctx, sess, expert.ID, out.ApprovalID, plan, out.ExecToken)
		case model.ApprovalRejected:
			if attempt < maxAttempts {
				reviseNote = out.Note // 修订后重提（上限 1 次，防打转）
				continue
			}
			return plan, nil // 二次拒绝按现状收口：方案报告保留（决策留痕在审批单与时间线），会话照常收尾
		case model.ApprovalCancelled:
			return nil, ekiterrors.New("审批单已被用户取消，会话终止")
		default: // expired：超时 deny by default
			return nil, ekiterrors.New("审批超时未批准，会话按失败收敛（deny by default）")
		}
	}
	// 不可达（循环内必 return）；防御性兜底按原报告收口。
	return plan, nil
}

// reviseDirectPlan 批F1 直派修订环节：带驳回意见重跑直派专家，产出修订版方案。
// 环节失败不炸整轮（fail-open 记账后由调用方按原报告收口——修订是增益面，直派
// 驳回收口的既有兜底仍是合法终点）。
func (p *Planner) reviseDirectPlan(ctx context.Context, sess *model.Session, target string,
	prev *protocol.Report, reviseNote string) (*protocol.Report, error) {
	steps, err := repo.ListStepsBySession(ctx, p.Deps().DB, sess.SessionID)
	if err != nil {
		p.LogWarn("直派修订取环节失败（按原报告收口）: session=%s err=%v", sess.SessionID, err)
		return nil, err
	}
	seq := 2
	if len(steps) > 0 {
		seq = steps[len(steps)-1].Seq + 1
	}
	instruction := "上一版方案被审批驳回，驳回意见：" + strings.TrimSpace(reviseNote) +
		"；必须实质修订（补齐驳回意见指出的缺口），不得原样重提。原方案以 artifacts 附上。"
	_, revised, rerr := p.Flow().RunAgentStep(ctx, sess, nil, seq, "ops-scheduler", target,
		"readonly", instruction, 1, []protocol.Report{*prev})
	if rerr != nil || revised == nil {
		p.LogWarn("直派修订环节失败（按原报告收口）: session=%s err=%v", sess.SessionID, rerr)
		return nil, ekiterrors.Newf("方案修订环节失败: %v", rerr)
	}
	return revised, nil
}

// PlanAndApprove 方案 → 审批 → 执行 → 验证（治理闭环；驳回修订最多 1 次）。
func (p *Planner) PlanAndApprove(ctx context.Context, sess *model.Session, input string, artifacts []protocol.Report) (*protocol.Report, error) {
	const maxAttempts = 2
	reviseNote := ""
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		instruction := "基于诊断结论生成自愈方案（文字方案：步骤+风险+回退）。原始诉求：" + input
		if attempt > 1 {
			instruction += "。上一版方案被驳回，驳回意见：" + reviseNote + "；必须实质修订，不得原样重提"
		}
		planStep, plan, err := p.Flow().RunAgentStep(ctx, sess, nil, 2, "ops-scheduler",
			agents.HealPlanSlug, "plan", instruction, 1, artifacts)
		if err != nil {
			return nil, ekiterrors.Wrap(err, "方案环节失败")
		}
		if plan.Recommendation == nil || plan.Recommendation.Action == protocol.ActionNone {
			return plan, nil // 方案权衡后无需执行
		}
		// 编目处方渲染（批次九十四）：change_ref+params → 模板代入得最终 steps——
		// planHash/审批卡/执行凭据全部以渲染后命令计（LLM 只给参数不给命令本体）。
		if plan.Recommendation.ChangeRef != "" {
			if err := p.Verifier().ApplyCuratedChange(plan); err != nil {
				return nil, err
			}
		} else if p.Deps().CuratedOnly && plan.Recommendation.RequiresExecution {
			return nil, ekiterrors.New("本站点已开启 approval.curated_only：执行类方案必须引用已装包的编目变更块（recommendation.change_ref），自由 steps 处方拒绝提审")
		}
		// 灾难命令黑名单前置到提审前：审批通过后才拦会白费整轮审批+凭据核销，驳回重提的
		// 修订机会也随之丢失。命中即失败收敛（报告写明被拦命令）；MCP server 端 safety 门
		// 仍为执行侧第二层。
		if dangerous := executors.ScreenSteps(plan.Recommendation.Steps.Std()); len(dangerous) > 0 {
			return nil, ekiterrors.Newf("方案包含被禁止的命令，已在提交审批前拦截: %v", dangerous)
		}
		// 执行内核必拒形态（$()/反引号命令替换）前置到提审前，但与灾难黑名单不同走
		// **回喂重写**而非失败收敛——形态问题方案环节可自愈（固定文件名/拆步），
		// 放行=过审批领凭据后死在执行第 N 步，白费整轮审批且会话 failed（实弹
		// 2026-10-10 两连：tar 备份名 $(date +%F-%H%M) 在第 3 步炸链；且链路径获批
		// 即执行——requires_execution=false 的方案照走 heal-execute，A4 实证——闸
		// 条件镜像 SubmitForApproval 真实执行分支：仅 ModePlan 获批不执行不受筛）。
		if policy.Normalize(sess.PolicyMode) != policy.ModePlan {
			if bad := executors.ScreenKernelForms(plan.Recommendation.Steps.Std()); len(bad) > 0 {
				if attempt < maxAttempts {
					reviseNote = "方案含执行内核必拒的命令替换形态（$()/反引号）：" +
						strings.Join(bad, "；") + "。修订要求：所有步骤不得出现命令替换——" +
						"备份/输出文件名改固定字面量（不要带时间戳变量），确需时间戳语义的拆成独立 date 步骤"
					continue
				}
				return nil, ekiterrors.Newf("方案包含执行内核必拒的命令替换形态，已在提交审批前拦截: %v", bad)
			}
		}
		// 执行防线：要真实执行的方案必须有明确目标机——空 host 时 shell_execute 的 host
		// 参数为空串，远端工具会按"本机"处理，处置动作静默落在 bianque 服务所在机器
		//（黑盒，治理不可接受）。只读诊断与文字方案不受此限。
		requiresHost := plan.Recommendation.RequiresExecution
		if ref := plan.Recommendation.ChangeRef; ref != "" {
			if def, ok := p.Deps().Reg.Change(ref); ok && def.Kind == agents.ChangeKindMCPTool {
				// mcp_tool 无 host 语义：审批后由平台代调包声明写工具。
				requiresHost = false
			}
		}
		if requiresHost && strings.TrimSpace(sess.Host) == "" {
			return nil, ekiterrors.New("会话未指定目标主机，拒绝提交执行类方案（防止命令静默落在服务本机）；请重新发起并填写目标主机")
		}
		if attempt > 1 {
			dup, err := p.Deps().Gate.HasSamePlanHash(ctx, sess.CaseID, planHash(plan))
			if err == nil && dup {
				return nil, ekiterrors.New("修订方案与驳回版本相同（plan_hash 一致），拒绝重提")
			}
		}

		// 提审→风险评估→审批闸门→决策→执行（与链 execute 节点共用的唯一治理管线）。
		status, note, final, err := p.SubmitForApproval(ctx, sess, plan, planStep)
		if err != nil {
			return nil, err
		}
		switch status {
		case model.ApprovalApproved:
			return final, nil
		case model.ApprovalRejected:
			reviseNote = note
			continue // 修订后重提
		}
		return nil, ekiterrors.Newf("审批状态异常: %s", status)
	}
	return nil, ekiterrors.Newf("方案经 %d 次提交仍未获批准，会话按失败收敛", maxAttempts)
}

// SubmitForApproval 提审→风险评估→审批闸门→决策分发（PlanAndApprove 与链 execute 节点
// 共用的唯一治理管线；spec 2026-09-18-chain-v2-workflow §14——LLM 生成方案与链预置方案
// 同一条法律，不造第二条执行路径）。前置校验（黑名单/主机/哈希去重）由调用方负责——
// 方案来源不同（LLM 生成 vs 模板预置），修订策略不同。
// 返回：approved+final=执行/计划收尾产物；rejected+note=调用方决定修订或终止（err=nil）；
// cancelled/expired/系统错误 → err 非 nil。
func (p *Planner) SubmitForApproval(ctx context.Context, sess *model.Session,
	plan *protocol.Report, planStep *model.CaseStep) (string, string, *protocol.Report, error) {
	// ② 风险评估环节（compliance/change-control LLM：独立评估，只升不降）。
	_, ccReport, ccErr := p.Flow().RunAgentStep(ctx, sess, &planStep.ID, 3, "ops-scheduler",
		agents.ChangeControlSlug, "readonly", "对方案做独立风险评估（等级/影响面/失败概率/回退完整性）", 1, []protocol.Report{*plan})
	if ccErr != nil || ccReport == nil {
		return "", "", nil, ekiterrors.Newf("风险评估环节失败: %v", ccErr)
	}
	llmRisk := rpt.RiskFromText(ccReport.Risk)
	if engineBase := rpt.RiskLevel(plan); engineBase > llmRisk {
		llmRisk = engineBase // 只升不降
	}
	// 编目声明风险档是引擎基线下限（批次九十四）：自定义 request_type 分档落 default=1
	// 时，编目档抬升兜底；LLM 评估仍在上方只升不降。
	if plan.Recommendation != nil && plan.Recommendation.CuratedRisk > llmRisk {
		llmRisk = plan.Recommendation.CuratedRisk
	}
	llmAssessment, _ := json.Marshal(ccReport)

	// ③ 审批环节（引擎）：created→running→waiting_approval→终态。生命周期骨架统一走
	// RunApprovalGate（链内人工闸门同一管线，批次二十九收敛）；审计门代批是提审路径
	// Submit 后的附加动作（afterSubmit），决策后续（修订重提/执行/计划收尾）是本路径语义。
	mode := policy.Normalize(sess.PolicyMode)
	// 提审前归一 request_type（批次六百三十五）：报告缺该字段时按 action 推导，
	// 不让上游 approval 的空值校验把整轮打成 failed。来源写入审计事件，模型漏填可追。
	requestType, rtSource := normalizePlanRequestType(plan)
	if rtSource != "report" {
		p.LogWarn("方案报告缺 request_type，已归一 session=%s request_type=%s source=%s", sess.SessionID, requestType, rtSource)
	}
	apStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStep.ID, Seq: 4, AgentSlug: agents.ChangeControlSlug,
		StepType: "approval", Depth: 1, Status: contract.StepCreated}
	out, err := p.RunApprovalGate(ctx, sess, contract.ApprovalGateSpec{
		Step: apStep, Slug: agents.ChangeControlSlug, Plan: plan, Risk: llmRisk,
		Assessment: llmAssessment, RequestType: requestType,
		AfterSubmit: func(approvalID string) {
			// 操作审计门（spec 2026-09-14-policy-modes-audit-gate-design §5 插点一）：
			// 每个执行类方案提审必过裁决并留痕；auto/full 矩阵放行 → 系统代批（decided_by=
			// system_policy，审批单/事件/token 与人工决策同一语义）；代批未落（竞态/拒绝）
			// 如实回退人工审批路径，不阻塞。confirm 模式裁决恒 need_human，行为与存量一致。
			dec := p.Publisher().Gate().Decide(ctx, policy.Op{Type: policy.OpPlanSubmit, Mode: mode, Risk: llmRisk})
			p.Publisher().Pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventOperationAudited, "info", map[string]any{
				"op_type": "plan_submit", "mode": string(mode), "verdict": string(dec.Verdict),
				"decider": string(dec.Decider), "rule_id": dec.RuleID, "reason": dec.Reason,
				"risk_level": llmRisk, "request_type": requestType, "request_type_source": rtSource,
			})
			if dec.Verdict == policy.VerdictAuto {
				if ok, derr := p.Deps().Gate.DecideSystem(ctx, approvalID, model.ApprovalApproved, dec.Reason); derr != nil || !ok {
					p.Logf("策略代批未落（回退人工审批）: approval=%s ok=%v err=%v", approvalID, ok, derr)
				}
			} else {
				// 会话授权命中（批次五十一同类 + 批次八十一全放行）：同类优先通配、
				// L4 恒不豁免（ConsumeSessionGrant 单源，链内闸门同消费——审查 P1-3）。
				p.ConsumeSessionGrant(ctx, sess, approvalID, requestType, llmRisk)
			}
		},
	})
	if err != nil {
		return "", "", nil, err
	}
	switch out.Status {
	case model.ApprovalApproved:
		if mode == policy.ModePlan {
			// 计划模式（spec §6）：获批不执行是缺省——token 已签不消费（一次性 HMAC
			// 无副作用，随审批单 approved 终态存在），会话照常收尾，报告标注未执行。
			// 批F1「批准并执行」：决策人携带 execute 意图（approval_execute_requested
			// 投影命中）且方案带执行面 ⇒ 走既有 ExecuteAndVerify（凭据核销+受审执行+
			// 后验验证）——「方案先出后批」的原地兑现正道；L4 双确认不受影响（意图帧
			// 只在真 approved 终态落定，见 ApprovalSvc.Decide）。
			if plan.Recommendation != nil && plan.Recommendation.RequiresExecution &&
				planExecuteRequested(ctx, p.Deps().DB, sess.SessionID, out.ApprovalID) {
				final, err := p.ExecuteAndVerify(ctx, sess, planStep.ID, out.ApprovalID, plan, out.ExecToken)
				return model.ApprovalApproved, out.Note, final, err
			}
			return model.ApprovalApproved, out.Note, p.FinalizePlanOnly(plan), nil
		}
		final, err := p.ExecuteAndVerify(ctx, sess, planStep.ID, out.ApprovalID, plan, out.ExecToken)
		return model.ApprovalApproved, out.Note, final, err
	case model.ApprovalRejected:
		return model.ApprovalRejected, out.Note, nil, nil
	case model.ApprovalCancelled: // 用户取消：会话已由取消 API 置 cancelled 终态
		return "", "", nil, ekiterrors.New("审批单已被用户取消，会话终止")
	default: // expired：超时 deny by default
		p.Publisher().Pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventApprovalExpired, "warn",
			map[string]any{"approval_id": out.ApprovalID, "policy": "超时未批一律不执行"})
		return "", "", nil, ekiterrors.New("审批超时未批准，会话按失败收敛（deny by default）")
	}
}

// contract.GateOutcome 审批闸门决策产物：决策后续的消费者各异——plan 路径消费 execToken/note，
// 链闸门只消费 status。
type GateOutcome struct {
	Status     string
	ApprovalID string
	ExecToken  string
	Note       string
}

// contract.ApprovalGateSpec 审批闸门环节参数：plan 提审与链内人工闸门共用同一生命周期骨架，
// 路径差异全部显式在此（spec 2026-09-20-backend-integration-round3 §9）。
type ApprovalGateSpec struct {
	Step        *model.CaseStep  // 未落库环节行（Create/迁移由 RunApprovalGate 负责）
	Slug        string           // pubStepFinished 的 agentSlug（提审=compliance/change-control，链=链 slug）
	Plan        *protocol.Report // 提审计划（链闸门=纯问语，无 Recommendation 无执行面）
	Risk        int
	Assessment  []byte
	RequestType string                  // EventApprovalRequested 的 request_type（plan.RequestType / chain_gate）
	AfterSubmit func(approvalID string) // Submit 成功后、等决策前的附加动作（审计门代批/链闸门通知）
}

// RunApprovalGate 审批闸门环节统一生命周期（批次二十九收敛 plan.go/chain_nodes.go 双份
// 手写——plan.go:75「唯一治理管线」的宣称至此对齐）：建步 created→running→waiting_approval
// → Gate.Submit（会话 running→waiting_approval + EventApprovalRequested）→ AwaitDecision
// （会话回迁 running）→ detached 终态收尾。迁移失败即收尾不留搁浅环节；waiting 迁移按
// 严格口径（ok=false 同失败——链侧原宽松口径 0 行会带病继续提审）；决策读取失败与
// 终态迁移用脱离 ctx（取消/停机/超时窗口防环节行永停 waiting_approval）。requested
// 事件 risk_level 取实际提审风险（此前提审路径写引擎基线，与审批单不一致）；decided
// 事件统一带 by（链侧 note 恒空）。决策后续（修订重提/执行/链终止）留调用方。
func (p *Planner) RunApprovalGate(ctx context.Context, sess *model.Session, sp contract.ApprovalGateSpec) (*contract.GateOutcome, error) {
	if err := repo.CreateStep(ctx, p.Deps().DB, sp.Step); err != nil {
		return nil, ekiterrors.Wrap(err, "审批环节建行失败")
	}
	stepID := sp.Step.ID
	if _, err := repo.TransitionStep(ctx, p.Deps().DB, stepID, contract.StepCreated, contract.StepRunning); err != nil {
		return nil, ekiterrors.Wrap(err, "审批环节启动失败")
	}
	if ok, err := repo.TransitionStep(ctx, p.Deps().DB, stepID, contract.StepRunning, contract.StepWaitingApproval); err != nil || !ok {
		_, _ = repo.SetStepError(ctx, p.Deps().DB, stepID, "进入等待审批态失败")
		p.Publisher().StepFinished(sess.SessionID, sess.CaseID, stepID, sp.Slug, contract.StepFailed)
		return nil, ekiterrors.Newf("审批环节进入等待态失败（ok=%v err=%v）", ok, err)
	}
	approvalID, err := p.Deps().Gate.Submit(ctx, sess, sp.Step, sp.Plan, sp.Risk, sp.Assessment)
	if err != nil {
		// 提交失败必须收尾环节（批次六百三十五实弹 sess-1120-vc2ezmxx）：环节已迁入
		// waiting_approval 才提审，失败后不收尾会留下**无审批行**的「等待审批」孤儿 ——
		// 会话 failed 而步骤永挂，恢复循环与前端都会把它当真实待批。
		// 状态机 waiting_approval 的合法出边只有 approved/rejected/expired/cancelled，
		// 「未真正提审成功」取 cancelled（环节作废，区别于执行失败）。
		reason := "提交审批失败: " + err.Error()
		_, _ = repo.SetStepError(ctx, p.Deps().DB, stepID, reason)
		if ok, terr := repo.TransitionStep(ctx, p.Deps().DB, stepID, contract.StepWaitingApproval, contract.StepCancelled); terr != nil || !ok {
			p.LogWarn("审批环节收尾失败（Submit 失败后迁 cancelled）step=%d ok=%v err=%v", stepID, ok, terr)
		}
		p.Publisher().StepFinished(sess.SessionID, sess.CaseID, stepID, sp.Slug, contract.StepCancelled)
		return nil, ekiterrors.Wrap(err, "提交审批失败")
	}
	// 进入等待审批态：迁移写**判返回值**（此前丢弃 ⇒「写不进去」与「他方已处理」
	// 都无声）。失败不阻断本轮（审批单已提交，决策仍会回来），但必须留痕 + 计数：
	// 会话留在 running ⇒ 等待期在控制台显 running，且恢复循环的 waiting_approval
	// 扫描扫不到它（编排进程若此时死亡，只能等 running 侧的事件静默收敛）。
	if ok, werr := repo.UpdateSessionStatus(ctx, p.Deps().DB, sess.SessionID, model.SessionRunning, model.SessionWaitingApproval); werr != nil {
		p.Logf("进入等待审批态失败 session=%s approval=%s: %v", sess.SessionID, approvalID, werr)
		metrics.ObserveSessionStatusWriteFailure(model.SessionRunning, model.SessionWaitingApproval)
	} else if !ok {
		p.LogWarn("进入等待审批态零行 session=%s approval=%s（他方已处理：并发取消/超时）", sess.SessionID, approvalID)
	}
	p.Publisher().Pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventApprovalRequested, "info",
		map[string]any{"approval_id": approvalID, "risk_level": sp.Risk, "request_type": sp.RequestType,
			"host": sess.Host}) // host 上事件：审批卡/时间线须能展示"命令将在哪台机器执行"
	if sp.AfterSubmit != nil {
		sp.AfterSubmit(approvalID)
	}

	status, execToken, note, err := p.Deps().Gate.AwaitDecision(ctx, approvalID)
	// 回迁运行态：判返回值 + 留痕（此前丢弃 ⇒ 会话可能永久滞留在 waiting_approval：
	// 终态写只认 running 起点 ⇒ 会话永不入终态，且恢复循环对它无能为力）。
	//
	// **刻意用编排 ctx 而非脱离 ctx**：取消路径的时序是「先发协作信号（编排 ctx 中止）
	// → 再条件迁移 waiting_approval → cancelled」（service/session Cancel）。回迁若用
	// 脱离 ctx，就**可能**在取消 API 落库前把会话改回 running ⇒ 取消 API 的条件迁移零行 ⇒
	// 用户侧看到「请重试取消」。此处的 ctx 连坐是**设计的一部分**，不是疏漏。
	if ok, werr := repo.UpdateSessionStatus(ctx, p.Deps().DB, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning); werr != nil {
		p.Logf("审批决策后回迁运行态失败 session=%s approval=%s: %v", sess.SessionID, approvalID, werr)
		metrics.ObserveSessionStatusWriteFailure(model.SessionWaitingApproval, model.SessionRunning)
	} else if !ok {
		p.LogWarn("审批决策后回迁运行态零行 session=%s approval=%s（他方已处理：并发取消/超时）", sess.SessionID, approvalID)
	}
	if err != nil {
		// 决策读取失败（用户取消/停机/DB 抖动）：环节必须收尾防搁浅——写入用脱离 ctx，
		// 取消/停机场景编排 ctx 已中止，GORM 直接丢写，环节行会永久停在 waiting_approval
		//（台账与事件流矛盾，会话终态后也不再被恢复循环扫描）。用户取消落 cancelled
		//（状态机合法迁移），其余场景迁移 failed 会被状态机拒绝、以 SetStepError 记账兜底。
		dctx, dcancel := contract.DetachedCtx()
		defer dcancel()
		stepStatus := contract.StepFailed
		if context.Cause(ctx) == contract.ErrUserCancelled {
			stepStatus = contract.StepCancelled
		}
		_, _ = repo.SetStepError(dctx, p.Deps().DB, stepID, "等待审批失败: "+err.Error())
		if _, terr := repo.TransitionStep(dctx, p.Deps().DB, stepID, contract.StepWaitingApproval, stepStatus); terr != nil {
			p.Logf("审批环节收尾迁移失败: approval=%s → %s: %v", approvalID, stepStatus, terr)
		}
		p.Publisher().StepFinished(sess.SessionID, sess.CaseID, stepID, sp.Slug, stepStatus)
		return nil, ekiterrors.Wrap(err, "等待审批失败")
	}
	// 迁移用脱离 ctx：决策恰在会话超时/取消前一瞬落地时编排 ctx 已死，环节行会
	// 永停 waiting_approval（台账不一致，实弹审计发现的极窄竞态窗口）。
	dctx, dcancel := contract.DetachedCtx()
	if _, terr := repo.TransitionStep(dctx, p.Deps().DB, stepID, contract.StepWaitingApproval, contract.ApprovalToStep(status)); terr != nil {
		p.Logf("审批环节终态迁移失败: approval=%s status=%s err=%v", approvalID, status, terr)
	}
	dcancel()
	p.Publisher().StepFinished(sess.SessionID, sess.CaseID, stepID, sp.Slug, contract.ApprovalToStep(status))
	p.Publisher().Pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventApprovalDecided, "info",
		map[string]any{"approval_id": approvalID, "status": status, "by": note})
	return &contract.GateOutcome{Status: status, ApprovalID: approvalID, ExecToken: execToken, Note: note}, nil
}

// ExecuteAndVerify 批准后的链式执行+验证：经 change-control 治理边派 heal-execute（dry-run）与 post-verify。
func (p *Planner) ExecuteAndVerify(ctx context.Context, sess *model.Session, planStepID uint64,
	approvalID string, plan *protocol.Report, token string) (*protocol.Report, error) {

	// 治理边断言：执行必经变更管控（全拓扑唯一 allow 边；矩阵配错=测试红）。
	if err := p.Deps().Guard.Assert(agents.ChangeControlSlug, agents.HealExecuteSlug, 2); err != nil {
		return nil, ekiterrors.Wrap(err, "执行派发被拓扑拒绝")
	}
	// 一次性核销执行凭据（§5.2）；失败=凭据不可信，拒绝执行并留痕。
	ok, err := p.Deps().Gate.ConsumeToken(ctx, approvalID, token)
	if err != nil || !ok {
		p.Publisher().Pub(sess.SessionID, sess.CaseID, &planStepID, eventbus.EventReportViolation, "error",
			map[string]any{"error": "执行凭据核销失败", "approval_id": approvalID})
		return nil, ekiterrors.Newf("执行凭据核销失败（拒绝执行）: %v", err)
	}

	// 灾难命令黑名单已在 PlanAndApprove 提审前拦截（此处不再重复——白费一轮审批）；
	// MCP server 端 safety 门为执行侧第二层。

	// 真执行：确定性执行器逐步骤调 shell_execute（不经 LLM——步骤文本已审批固化）。
	execStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStepID, Seq: 4, AgentSlug: agents.HealExecuteSlug,
		StepType: "execute", Depth: 2, Status: contract.StepCreated}
	if err := repo.CreateStep(ctx, p.Deps().DB, execStep); err != nil {
		return nil, err
	}
	_, _ = repo.TransitionStep(ctx, p.Deps().DB, execStep.ID, contract.StepCreated, contract.StepRunning)
	pub := func(typ, level string, payload map[string]any) {
		p.Publisher().Pub(sess.SessionID, sess.CaseID, &execStep.ID, typ, level, payload)
	}
	var exec *protocol.Report
	var snaps []executors.Snapshots
	if p.Deps().Pool != nil {
		base, executorName, terr := p.Verifier().BuildExecutor(ctx, sess, approvalID, plan)
		if terr != nil {
			_, _ = repo.SetStepError(ctx, p.Deps().DB, execStep.ID, terr.Error())
			p.Publisher().StepFinished(sess.SessionID, sess.CaseID, execStep.ID, agents.HealExecuteSlug, contract.StepFailed)
			return nil, ekiterrors.Wrap(terr, "取执行工具失败")
		}
		// 操作审计门（spec §5 插点二·执行面）：已批准步骤逐次审计复读（verdict 恒 auto，
		// 审批+一次性凭据在上游把关）；deny 分支矩阵层不可达（execute_step 恒放行），留痕为审计主语义。
		inv := runner.WithAuditGate(p.Publisher().Gate(),
			policy.Op{Type: policy.OpExecuteStep, Mode: policy.Normalize(sess.PolicyMode), Tool: contract.ExecutorShortName(executorName), Mutating: policy.Mutating(true)},
			func(op policy.Op, dec policy.Decision) {
				p.Publisher().Pub(sess.SessionID, sess.CaseID, &execStep.ID, eventbus.EventOperationAudited, "info", map[string]any{
					"op_type": "execute_step", "tool": op.Tool, "mode": string(op.Mode),
					"verdict": string(dec.Verdict), "decider": string(dec.Decider),
					"rule_id": dec.RuleID, "reason": dec.Reason,
				})
			}, base)
		// 真实前后状态对比：执行前后各采一次只读性能快照，作 post-verify 对比证据
		// （采集失败不阻塞执行链，快照缺失在验证报告中如实标注）。
		beforeSnap := p.Flow().CollectSnapshot(ctx, sess.Host)
		exec, err = executors.RealRun(ctx, plan, executors.RealRunDeps{
			Host: sess.Host, ShellTool: inv,
			Executor: executorName,
			Publish:  func(typ, level string, payload map[string]any) { pub(typ, level, payload) },
			// 部分放行（批736）：判据单源=审批行 approved_steps（BuildExecutor
			// 凭据签发同源读取）——未放行步双保险（凭据位空=SKIPPED 形态 +
			// Skip 钩子=根本不调工具不落目标机）。
			Skip: approvedStepFilter(ctx, p.Deps().DB, approvalID),
		})
		if afterSnap := p.Flow().CollectSnapshot(ctx, sess.Host); beforeSnap != "" || afterSnap != "" {
			snaps = append(snaps, executors.Snapshots{Before: beforeSnap, After: afterSnap})
		}
		// 受审变更执行回执（批次九十四）：执行器/编目出处/步骤数汇总留痕——
		// 修复闭环（告警关联核销/审计检索）的锚点事件。
		pub(eventbus.EventRemediationExecuted, "info", map[string]any{
			"approval_id": approvalID, "host": sess.Host, "executor": executorName,
			"change_ref": plan.Recommendation.ChangeRef, "steps": len(plan.Recommendation.Steps.Std()),
			"curated": plan.Recommendation.ChangeRef != "",
		})
	} else {
		// Pool 未装配（MCP 全禁用/未配置）：已批准方案此前静默降级为演练——执行语义变了
		// 却无任何留痕。显式发 warn 事件（时间线可见 + 审计可查），报告内 dry-run 标注不变。
		pub(eventbus.EventExecutionDegraded, "warn", map[string]any{
			"reason": "mcp_pool_unavailable", "host": sess.Host,
		})
		exec, err = executors.DryRun(ctx, plan, func(typ, level string, payload map[string]any) {
			payload["host"] = sess.Host // 演练事件同样标注目标机（与 RealRun 事件字段对齐）
			pub(typ, level, payload)
		})
	}
	if err != nil {
		_, _ = repo.SetStepError(ctx, p.Deps().DB, execStep.ID, err.Error())
		p.Publisher().StepFinished(sess.SessionID, sess.CaseID, execStep.ID, agents.HealExecuteSlug, contract.StepFailed)
		return nil, ekiterrors.Wrap(err, "执行失败")
	}
	if raw, jerr := json.Marshal(exec); jerr == nil {
		_ = repo.SetStepReport(ctx, p.Deps().DB, execStep.ID, raw)
	}
	_, _ = repo.TransitionStep(ctx, p.Deps().DB, execStep.ID, contract.StepRunning, contract.StepSucceeded)
	p.Publisher().StepFinished(sess.SessionID, sess.CaseID, execStep.ID, agents.HealExecuteSlug, contract.StepSucceeded)

	// 验证环节：change-control → post-verify。
	if err := p.Deps().Guard.Assert(agents.ChangeControlSlug, agents.PostVerifySlug, 2); err != nil {
		return nil, ekiterrors.Wrap(err, "验证派发被拓扑拒绝")
	}
	verify := executors.VerifyReport(plan, exec, snaps...)
	// 恢复确认（批次九十五二阶段）：告警解除确认 + 编目 verify_readonly 两路增益证据；
	// 未通过 → 验证置信降 low（既有 needsReviewOutcome 自动落会话 needs_review 终态标记）。
	if rec := p.Verifier().VerifyRemediation(ctx, sess, plan); len(rec.Evidence) > 0 || rec.Degraded {
		verify.Evidence = append(verify.Evidence, rec.Evidence...)
		if rec.Degraded {
			verify.Confidence = protocol.ConfidenceLow
			verify.Conclusion = strings.TrimSpace(verify.Conclusion) + "；恢复确认未通过（告警未解除/编目只读验证非零）——结果存疑，转人工复核"
			pub(eventbus.EventReportViolation, "warn", map[string]any{
				"reason": "recovery_check_failed", "notes": rec.Notes,
			})
		}
	}
	vStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStepID, Seq: 5, AgentSlug: agents.PostVerifySlug,
		StepType: "verify", Depth: 2, Status: contract.StepCreated}
	if err := repo.CreateStep(ctx, p.Deps().DB, vStep); err != nil {
		return nil, err
	}
	if raw, err := json.Marshal(verify); err == nil {
		_ = repo.SetStepReport(ctx, p.Deps().DB, vStep.ID, raw)
	}
	if _, err := repo.TransitionStep(ctx, p.Deps().DB, vStep.ID, contract.StepCreated, contract.StepRunning); err != nil {
		return nil, ekiterrors.Wrap(err, "验证环节启动失败")
	}
	// created→succeeded 是转移表非法转移（守卫接线后会 0 行落空，环节永远停在 created）：
	// 走 created→running→succeeded 标准两段。失败语义显性化：验证未通过/未验证（低置信）
	// 时环节落 failed（环节树红叉可见），不再一律 succeeded——正文诚实但状态层全绿，
	// 只看状态的下游自动化完全不可见失败。
	vStatus := contract.StepSucceeded
	if verify.Confidence == protocol.ConfidenceLow {
		vStatus = contract.StepFailed
	}
	if _, err := repo.TransitionStep(ctx, p.Deps().DB, vStep.ID, contract.StepRunning, vStatus); err != nil {
		return nil, ekiterrors.Wrap(err, "验证环节收敛失败")
	}
	p.Publisher().StepFinished(sess.SessionID, sess.CaseID, vStep.ID, agents.PostVerifySlug, vStatus)
	return verify, nil
}

// FinalizePlanOnly 计划模式的批准收尾（spec 2026-09-14-policy-modes-audit-gate-design §6）：
// 方案获批但不执行。会话由 HandleTask 常规收尾落 succeeded，报告 Summary 标注「未执行」——
// 前端「以此方案执行」用方案文本组装新会话（confirm 缺省）再走完整治理链。
// 不原地二次执行的原因：执行依赖存活编排协程与 token 生命周期，跨用户决策时间点持有
// 协程不可靠；新会话执行语义最干净（spec §6 取舍记录）。
// 批F1 起「原地执行」有了受审正道：决策人携带 execute=true 时走 ExecuteAndVerify
// （见 planExecuteRequested）——本方法保持「仅认可」缺省语义（deny-by-default）。
func (p *Planner) FinalizePlanOnly(plan *protocol.Report) *protocol.Report {
	marked := *plan
	marked.Summary = strings.TrimSpace(marked.Summary) + "；【计划模式】方案已批准、未执行（执行请以此方案新发起会话）"
	return &marked
}

// planExecuteExecuteRetryWindow 意图投影读取的窄窗竞态兜底总量（约 1s）：决策 CAS
// （上游内核）与意图帧落库（ApprovalSvc.Decide 收尾）分属两处写入，引擎被 notify
// 唤醒可能先于帧落库。plan 档获批本就是人审节拍，兜窗不构成可感延迟。
const planExecuteRequestedRetry = 6

// planExecuteRequested 批F1：plan 档「批准并执行」意图投影读取——ApprovalSvc.Decide
// 在 CAS 成功且单到 approved 终态时落 approval_execute_requested 帧（零 DDL，与批C3
// delegate_to 同一投影纪律），本函数是引擎侧唯一消费点。同会话多张单靠载荷 approval_id
// 对齐防串帧。读取失败/超窗一律 false（deny-by-default：拿不准就不执行，照旧收尾）。
func planExecuteRequested(ctx context.Context, db *gorm.DB, sessionID, approvalID string) bool {
	if db == nil || approvalID == "" {
		return false
	}
	for i := 0; i < planExecuteRequestedRetry; i++ {
		if evs, err := repo.ListEventsByType(ctx, db, sessionID, events.KindApprovalExecuteRequested, 20); err == nil {
			for _, ev := range evs {
				var p struct {
					ApprovalID string `json:"approval_id"`
				}
				if json.Unmarshal(ev.Payload, &p) == nil && p.ApprovalID == approvalID {
					return true
				}
			}
		}
		// 末次迭代不再睡（批F1 fix I-1①）：读不到就是读不到，白等 150ms 纯延迟。
		if i == planExecuteRequestedRetry-1 {
			return false
		}
		if timex.SleepContext(ctx, 150*time.Millisecond) != nil {
			return false
		}
	}
	return false
}

// ConsumeSessionGrant 会话授权命中 → 系统代批（同类优先于通配；risk≥4 恒不查——
// 任何宽松授予不豁免高危确认）。plan 提审与链内闸门两处消费同一单源（批次八十二
// 收口：此前链闸门只写授权键不消费，勾「同类/全部放行」后依旧阻塞等人工）。
func (p *Planner) ConsumeSessionGrant(ctx context.Context, sess *model.Session, approvalID, requestType string, riskLevel int) {
	if riskLevel >= 4 {
		return
	}
	if g, gerr := repo.GetSessionGrant(ctx, p.Deps().DB, sess.SessionID, requestType); gerr == nil && g != nil {
		if ok, derr := p.Deps().Gate.DecideSystem(ctx, approvalID, model.ApprovalApproved,
			fmt.Sprintf("session_grant:%d 本会话已批准同类方案（%s），自动放行", g.ID, requestType)); derr != nil || !ok {
			p.Logf("会话同类代批未落（回退人工审批）: approval=%s ok=%v err=%v", approvalID, ok, derr)
		}
		return
	}
	if g, gerr := repo.GetSessionGrant(ctx, p.Deps().DB, sess.SessionID, model.SessionGrantKeyAll); gerr == nil && g != nil {
		if ok, derr := p.Deps().Gate.DecideSystem(ctx, approvalID, model.ApprovalApproved,
			fmt.Sprintf("session_grant:%d 本会话已明示全部放行（%s 自动放行；L4 仍每次确认）", g.ID, requestType)); derr != nil || !ok {
			p.Logf("会话全放行代批未落（回退人工审批）: approval=%s ok=%v err=%v", approvalID, ok, derr)
		}
	}
}

// planHash 方案快照哈希（防驳回后原样重提，§5.1）。
func planHash(plan *protocol.Report) string {
	raw, _ := json.Marshal(plan)
	return encoding.Sha256Hex(raw)
}

// approvedStepFilter 部分放行跳过判定（批736）：审批行 approved_steps 的闭包单源
// （nil=行缺失/空串/解析失败=全量放行，fail-open 与凭据签发同口径）。
func approvedStepFilter(ctx context.Context, db *gorm.DB, approvalID string) func(seq int) bool {
	if db == nil {
		return nil
	}
	var row struct{ ApprovedSteps string }
	if err := db.WithContext(ctx).Table("bq_approval").
		Select("approved_steps").Where("approval_id = ?", approvalID).
		Scan(&row).Error; err != nil || row.ApprovedSteps == "" {
		return nil
	}
	var seqs []int
	if err := json.Unmarshal([]byte(row.ApprovedSteps), &seqs); err != nil || len(seqs) == 0 {
		return nil
	}
	allow := make(map[int]bool, len(seqs))
	for _, n := range seqs {
		allow[n] = true
	}
	return func(seq int) bool { return !allow[seq] }
}
