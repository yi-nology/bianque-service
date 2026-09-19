package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/executors"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 治理闭环：方案 → 独立风险评估 → 审批闸门 → 一次性凭据执行 → 处置验证。

// planAndApprove 方案 → 审批 → 执行 → 验证（治理闭环；驳回修订最多 1 次）。
func (s *Scheduler) planAndApprove(ctx context.Context, sess *model.Session, input string, artifacts []protocol.Report) (*protocol.Report, error) {
	const maxAttempts = 2
	reviseNote := ""
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		instruction := "基于诊断结论生成自愈方案（文字方案：步骤+风险+回退）。原始诉求：" + input
		if attempt > 1 {
			instruction += "。上一版方案被驳回，驳回意见：" + reviseNote + "；必须实质修订，不得原样重提"
		}
		planStep, plan, err := s.runAgentStep(ctx, sess, nil, 2, "ops-scheduler",
			"workflow/heal-plan", "plan", instruction, 1, artifacts)
		if err != nil {
			return nil, fmt.Errorf("方案环节失败: %w", err)
		}
		if plan.Recommendation == nil || plan.Recommendation.Action == protocol.ActionNone {
			return plan, nil // 方案权衡后无需执行
		}
		// 灾难命令黑名单前置到提审前：审批通过后才拦会白费整轮审批+凭据核销，驳回重提的
		// 修订机会也随之丢失。命中即失败收敛（报告写明被拦命令）；MCP server 端 safety 门
		// 仍为执行侧第二层。
		if dangerous := executors.ScreenSteps(plan.Recommendation.Steps.Std()); len(dangerous) > 0 {
			return nil, fmt.Errorf("方案包含被禁止的命令，已在提交审批前拦截: %v", dangerous)
		}
		// 执行防线：要真实执行的方案必须有明确目标机——空 host 时 shell_execute 的 host
		// 参数为空串，远端工具会按"本机"处理，处置动作静默落在 bianque 服务所在机器
		//（黑盒，治理不可接受）。只读诊断与文字方案不受此限。
		if plan.Recommendation.RequiresExecution && strings.TrimSpace(sess.Host) == "" {
			return nil, fmt.Errorf("会话未指定目标主机，拒绝提交执行类方案（防止命令静默落在服务本机）；请重新发起并填写目标主机")
		}
		if attempt > 1 {
			dup, err := s.d().Gate.HasSamePlanHash(ctx, sess.CaseID, planHash(plan))
			if err == nil && dup {
				return nil, fmt.Errorf("修订方案与驳回版本相同（plan_hash 一致），拒绝重提")
			}
		}

		// 提审→风险评估→审批闸门→决策→执行（与链 execute 节点共用的唯一治理管线）。
		status, note, final, err := s.submitForApproval(ctx, sess, plan, planStep)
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
		return nil, fmt.Errorf("审批状态异常: %s", status)
	}
	return nil, fmt.Errorf("方案经 %d 次提交仍未获批准，会话按失败收敛", maxAttempts)
}

// submitForApproval 提审→风险评估→审批闸门→决策分发（planAndApprove 与链 execute 节点
// 共用的唯一治理管线；spec 2026-09-18-chain-v2-workflow §14——LLM 生成方案与链预置方案
// 同一条法律，不造第二条执行路径）。前置校验（黑名单/主机/哈希去重）由调用方负责——
// 方案来源不同（LLM 生成 vs 模板预置），修订策略不同。
// 返回：approved+final=执行/计划收尾产物；rejected+note=调用方决定修订或终止（err=nil）；
// cancelled/expired/系统错误 → err 非 nil。
func (s *Scheduler) submitForApproval(ctx context.Context, sess *model.Session,
	plan *protocol.Report, planStep *model.CaseStep) (string, string, *protocol.Report, error) {
	// ② 风险评估环节（compliance/change-control LLM：独立评估，只升不降）。
	_, ccReport, ccErr := s.runAgentStep(ctx, sess, &planStep.ID, 3, "ops-scheduler",
		"compliance/change-control", "readonly", "对方案做独立风险评估（等级/影响面/失败概率/回退完整性）", 1, []protocol.Report{*plan})
	if ccErr != nil || ccReport == nil {
		return "", "", nil, fmt.Errorf("风险评估环节失败: %v", ccErr)
	}
	llmRisk := riskFromText(ccReport.Risk)
	if engineBase := riskLevel(plan); engineBase > llmRisk {
		llmRisk = engineBase // 只升不降
	}
	llmAssessment, _ := json.Marshal(ccReport)

	// ③ 审批环节（引擎）：created→running→waiting_approval→终态。迁移失败落终态，不留搁浅环节。
	apStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStep.ID, Seq: 4, AgentSlug: "compliance/change-control",
		StepType: "approval", Depth: 1, Status: stepCreated}
	if err := repo.CreateStep(ctx, s.d().DB, apStep); err != nil {
		return "", "", nil, err
	}
	if _, err := repo.TransitionStep(ctx, s.d().DB, apStep.ID, stepCreated, stepRunning); err != nil {
		return "", "", nil, fmt.Errorf("审批环节启动失败: %w", err)
	}
	if ok, err := repo.TransitionStep(ctx, s.d().DB, apStep.ID, stepRunning, stepWaitingApproval); err != nil || !ok {
		_, _ = repo.SetStepError(ctx, s.d().DB, apStep.ID, "进入等待审批态失败")
		s.pubStepFinished(sess.SessionID, sess.CaseID, apStep.ID, "compliance/change-control", stepFailed)
		return "", "", nil, fmt.Errorf("审批环节进入等待态失败（ok=%v err=%v）", ok, err)
	}
	approvalID, err := s.d().Gate.Submit(ctx, sess, apStep, plan, llmRisk, llmAssessment)
	if err != nil {
		return "", "", nil, fmt.Errorf("提交审批失败: %w", err)
	}
	_, _ = repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, model.SessionRunning, model.SessionWaitingApproval)
	s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventApprovalRequested, "info",
		map[string]any{"approval_id": approvalID, "risk_level": riskLevel(plan), "request_type": plan.RequestType,
			"host": sess.Host}) // host 上事件：审批卡/时间线须能展示"命令将在哪台机器执行"

	// 操作审计门（spec 2026-09-14-policy-modes-audit-gate-design §5 插点一）：
	// 每个执行类方案提审必过裁决并留痕；auto/full 矩阵放行 → 系统代批（decided_by=
	// system_policy，审批单/事件/token 与人工决策同一语义）；代批未落（竞态/拒绝）如实
	// 回退人工审批路径，不阻塞。confirm 模式裁决恒 need_human，行为与存量逐字节一致。
	mode := policy.Normalize(sess.PolicyMode)
	dec := s.policyGate().Decide(ctx, policy.Op{Type: policy.OpPlanSubmit, Mode: mode, Risk: llmRisk})
	s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventOperationAudited, "info", map[string]any{
		"op_type": "plan_submit", "mode": string(mode), "verdict": string(dec.Verdict),
		"decider": string(dec.Decider), "rule_id": dec.RuleID, "reason": dec.Reason,
		"risk_level": llmRisk, "request_type": plan.RequestType,
	})
	if dec.Verdict == policy.VerdictAuto {
		if ok, derr := s.d().Gate.DecideSystem(ctx, approvalID, model.ApprovalApproved, dec.Reason); derr != nil || !ok {
			s.logf("策略代批未落（回退人工审批）: approval=%s ok=%v err=%v", approvalID, ok, derr)
		}
	}

	status, execToken, note, err := s.d().Gate.AwaitDecision(ctx, approvalID)
	_, _ = repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning)
	if err != nil {
		// 决策读取失败（用户取消/停机/DB 抖动）：环节必须收尾防搁浅——写入用脱离 ctx，
		// 取消/停机场景编排 ctx 已中止，GORM 直接丢写，环节行会永久停在 waiting_approval
		//（台账与事件流矛盾，会话终态后也不再被恢复循环扫描）。用户取消落 cancelled
		//（状态机合法迁移），其余场景迁移 failed 会被状态机拒绝、以 SetStepError 记账兜底。
		dctx, dcancel := detachedCtx()
		defer dcancel()
		stepStatus := stepFailed
		if context.Cause(ctx) == ErrUserCancelled {
			stepStatus = stepCancelled
		}
		_, _ = repo.SetStepError(dctx, s.d().DB, apStep.ID, "等待审批失败: "+err.Error())
		if _, terr := repo.TransitionStep(dctx, s.d().DB, apStep.ID, stepWaitingApproval, stepStatus); terr != nil {
			s.logf("审批环节收尾迁移失败: approval=%s → %s: %v", approvalID, stepStatus, terr)
		}
		s.pubStepFinished(sess.SessionID, sess.CaseID, apStep.ID, "compliance/change-control", stepStatus)
		return "", "", nil, fmt.Errorf("等待审批失败: %w", err)
	}
	// 迁移用脱离 ctx：决策恰在会话超时/取消前一瞬落地时编排 ctx 已死，环节行会
	// 永停 waiting_approval（台账不一致，实弹审计发现的极窄竞态窗口）。
	dctx, dcancel := detachedCtx()
	if _, terr := repo.TransitionStep(dctx, s.d().DB, apStep.ID, stepWaitingApproval, approvalToStep(status)); terr != nil {
		s.logf("审批环节终态迁移失败: approval=%s status=%s err=%v", approvalID, status, terr)
	}
	dcancel()
	s.pubStepFinished(sess.SessionID, sess.CaseID, apStep.ID, "compliance/change-control", approvalToStep(status))
	s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventApprovalDecided, "info",
		map[string]any{"approval_id": approvalID, "status": status, "by": note})

	switch status {
	case model.ApprovalApproved:
		if mode == policy.ModePlan {
			// 计划模式：方案获批但不执行（spec §6）——token 已签不消费（一次性 HMAC
			// 无副作用，随审批单 approved 终态存在），会话照常收尾，报告标注未执行。
			return model.ApprovalApproved, note, s.finalizePlanOnly(plan), nil
		}
		final, err := s.executeAndVerify(ctx, sess, planStep.ID, approvalID, plan, execToken)
		return model.ApprovalApproved, note, final, err
	case model.ApprovalRejected:
		return model.ApprovalRejected, note, nil, nil
	case model.ApprovalCancelled: // 用户取消：会话已由取消 API 置 cancelled 终态
		return "", "", nil, fmt.Errorf("审批单已被用户取消，会话终止")
	default: // expired：超时 deny by default
		s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventApprovalExpired, "warn",
			map[string]any{"approval_id": approvalID, "policy": "超时未批一律不执行"})
		return "", "", nil, fmt.Errorf("审批超时未批准，会话按失败收敛（deny by default）")
	}
}

// executeAndVerify 批准后的链式执行+验证：经 change-control 治理边派 heal-execute（dry-run）与 post-verify。
func (s *Scheduler) executeAndVerify(ctx context.Context, sess *model.Session, planStepID uint64,
	approvalID string, plan *protocol.Report, token string) (*protocol.Report, error) {

	// 治理边断言：执行必经变更管控（全拓扑唯一 allow 边；矩阵配错=测试红）。
	if err := s.d().Guard.Assert("compliance/change-control", "workflow/heal-execute", 2); err != nil {
		return nil, fmt.Errorf("执行派发被拓扑拒绝: %w", err)
	}
	// 一次性核销执行凭据（§5.2）；失败=凭据不可信，拒绝执行并留痕。
	ok, err := s.d().Gate.ConsumeToken(ctx, approvalID, token)
	if err != nil || !ok {
		s.pub(sess.SessionID, sess.CaseID, &planStepID, eventbus.EventReportViolation, "error",
			map[string]any{"error": "执行凭据核销失败", "approval_id": approvalID})
		return nil, fmt.Errorf("执行凭据核销失败（拒绝执行）: %v", err)
	}

	// 灾难命令黑名单已在 planAndApprove 提审前拦截（此处不再重复——白费一轮审批）；
	// MCP server 端 safety 门为执行侧第二层。

	// 真执行：确定性执行器逐步骤调 shell_execute（不经 LLM——步骤文本已审批固化）。
	execStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStepID, Seq: 4, AgentSlug: "workflow/heal-execute",
		StepType: "execute", Depth: 2, Status: stepCreated}
	if err := repo.CreateStep(ctx, s.d().DB, execStep); err != nil {
		return nil, err
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, execStep.ID, stepCreated, stepRunning)
	pub := func(typ, level string, payload map[string]any) {
		s.pub(sess.SessionID, sess.CaseID, &execStep.ID, typ, level, payload)
	}
	var exec *protocol.Report
	var snaps []executors.Snapshots
	if s.d().Pool != nil {
		shellTool, terr := s.toolsForServer(ctx, "terminal-assistant", []string{"shell_execute"})
		if terr != nil {
			_, _ = repo.SetStepError(ctx, s.d().DB, execStep.ID, terr.Error())
			s.pubStepFinished(sess.SessionID, sess.CaseID, execStep.ID, "workflow/heal-execute", stepFailed)
			return nil, fmt.Errorf("取执行工具失败: %w", terr)
		}
		inv, iok := shellTool.(tool.InvokableTool)
		if !iok {
			// 类型断言失败同失败路径收尾：漏掉会把环节行永久留在 running（僵尸态）
			_, _ = repo.SetStepError(ctx, s.d().DB, execStep.ID, "shell_execute 不是可调用工具")
			s.pubStepFinished(sess.SessionID, sess.CaseID, execStep.ID, "workflow/heal-execute", stepFailed)
			return nil, fmt.Errorf("shell_execute 不是可调用工具")
		}
		inv = runner.WithTimeoutFor(s.execTimeout(), inv) // 真执行与 agent 采集面同防护：远端命令挂起不冻结会话协程；超时与 mcp.tool_timeout 同源
		// 操作审计门（spec §5 插点二·执行面）：已批准步骤逐次审计复读（verdict 恒 auto，
		// 审批+一次性凭据在上游把关）；deny 分支矩阵层不可达（execute_step 恒放行），留痕为审计主语义。
		inv = runner.WithAuditGate(s.policyGate(),
			policy.Op{Type: policy.OpExecuteStep, Mode: policy.Normalize(sess.PolicyMode), Tool: "shell_execute", Mutating: true},
			func(op policy.Op, dec policy.Decision) {
				s.pub(sess.SessionID, sess.CaseID, &execStep.ID, eventbus.EventOperationAudited, "info", map[string]any{
					"op_type": "execute_step", "tool": op.Tool, "mode": string(op.Mode),
					"verdict": string(dec.Verdict), "decider": string(dec.Decider),
					"rule_id": dec.RuleID, "reason": dec.Reason,
				})
			}, inv)
		// 真实前后状态对比：执行前后各采一次只读性能快照，作 post-verify 对比证据
		// （采集失败不阻塞执行链，快照缺失在验证报告中如实标注）。
		beforeSnap := s.collectSnapshot(ctx, sess.Host)
		exec, err = executors.RealRun(ctx, plan, executors.RealRunDeps{
			Host: sess.Host, ShellTool: inv,
			Publish: func(typ, level string, payload map[string]any) { pub(typ, level, payload) },
		})
		if afterSnap := s.collectSnapshot(ctx, sess.Host); beforeSnap != "" || afterSnap != "" {
			snaps = append(snaps, executors.Snapshots{Before: beforeSnap, After: afterSnap})
		}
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
		_, _ = repo.SetStepError(ctx, s.d().DB, execStep.ID, err.Error())
		s.pubStepFinished(sess.SessionID, sess.CaseID, execStep.ID, "workflow/heal-execute", stepFailed)
		return nil, fmt.Errorf("执行失败: %w", err)
	}
	if raw, jerr := json.Marshal(exec); jerr == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, execStep.ID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, execStep.ID, stepRunning, stepSucceeded)
	s.pubStepFinished(sess.SessionID, sess.CaseID, execStep.ID, "workflow/heal-execute", stepSucceeded)

	// 验证环节：change-control → post-verify。
	if err := s.d().Guard.Assert("compliance/change-control", "compliance/post-verify", 2); err != nil {
		return nil, fmt.Errorf("验证派发被拓扑拒绝: %w", err)
	}
	verify := executors.VerifyReport(plan, exec, snaps...)
	vStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStepID, Seq: 5, AgentSlug: "compliance/post-verify",
		StepType: "verify", Depth: 2, Status: stepCreated}
	if err := repo.CreateStep(ctx, s.d().DB, vStep); err != nil {
		return nil, err
	}
	if raw, err := json.Marshal(verify); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, vStep.ID, raw)
	}
	if _, err := repo.TransitionStep(ctx, s.d().DB, vStep.ID, stepCreated, stepRunning); err != nil {
		return nil, fmt.Errorf("验证环节启动失败: %w", err)
	}
	// created→succeeded 是转移表非法转移（守卫接线后会 0 行落空，环节永远停在 created）：
	// 走 created→running→succeeded 标准两段。失败语义显性化：验证未通过/未验证（低置信）
	// 时环节落 failed（环节树红叉可见），不再一律 succeeded——正文诚实但状态层全绿，
	// 只看状态的下游自动化完全不可见失败。
	vStatus := stepSucceeded
	if verify.Confidence == protocol.ConfidenceLow {
		vStatus = stepFailed
	}
	if _, err := repo.TransitionStep(ctx, s.d().DB, vStep.ID, stepRunning, vStatus); err != nil {
		return nil, fmt.Errorf("验证环节收敛失败: %w", err)
	}
	s.pubStepFinished(sess.SessionID, sess.CaseID, vStep.ID, "compliance/post-verify", vStatus)
	return verify, nil
}

// finalizePlanOnly 计划模式的批准收尾（spec 2026-09-14-policy-modes-audit-gate-design §6）：
// 方案获批但不执行。会话由 HandleTask 常规收尾落 succeeded，报告 Summary 标注「未执行」——
// 前端「以此方案执行」用方案文本组装新会话（confirm 缺省）再走完整治理链。
// 不原地二次执行的原因：执行依赖存活编排协程与 token 生命周期，跨用户决策时间点持有
// 协程不可靠；新会话执行语义最干净（spec §6 取舍记录）。
func (s *Scheduler) finalizePlanOnly(plan *protocol.Report) *protocol.Report {
	marked := *plan
	marked.Summary = strings.TrimSpace(marked.Summary) + "；【计划模式】方案已批准、未执行（执行请以此方案新发起会话）"
	return &marked
}
