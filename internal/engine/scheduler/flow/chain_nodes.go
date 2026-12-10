package flow

// 诊断链 v2 节点执行器（spec 2026-09-18-chain-v2-workflow §6）。
// 节点五类：agent（复用 RunAgentStep）/ tool（MCP 只读直调）/ condition（确定性分支）/
// approval（人工闸门，整段复用 plan.go 的 Gate 内联模式）/ notify（有损推送不阻塞）。
// 铁律：链节点永不直接产生写操作；分支判定是代码不是 LLM；失败降级留痕不阻塞（approval 除外）。

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/executors"
	rpt "git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/report"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/guardx/logredact"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// pubChainNode 链节点执行留痕（chain_node 事件）：path 与控制台画布节点 id 同构
// （"2"=主干第 3 步 / "2/then/0"=条件命中分支 / "3/branch/1/0"=并行分支），会话页
// 运行时拓扑据此把执行状态高亮回画布。status 与 CaseStep 终态同词表
// （succeeded/failed/skipped）+ 闸门扩展（running/waiting/approved/rejected/expired/blocked）。
func (e *Engine) pubChainNode(sess *model.Session, st *contract.ChainRunState, path, nodeType, status string, extra map[string]any) {
	path = st.PathPrefix + path // 子链命名空间（M4-C）
	payload := map[string]any{"chain": st.ChainSlug, "path": path, "node_type": nodeType, "status": status}
	// 图模型（spec 2026-10-22 §5.7）：path 段即 node_id —— 增补 node_id 字段，
	// 让消费方不必猜「path 是不是节点 id」（v2 树模型的 path 是层级路径）。
	if st.Graph {
		payload["node_id"] = path
	}
	maps.Copy(payload, extra)
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventChainNode, "info", payload)
}

// runAgentNode agent 节点共用执行器（主干与并行分支此前两处逐字复制，仅降级文案与
// artifacts 视野不同，2026-10-04 收口）：渲染→钉扎技能→running 留痕→RunAgentStep→
// 成败落账+指标。arts=本次调用的 artifacts 视野（主干=实时 st.Chain；并行分支=预分配
// 只读快照）；degradedWhy=降级文案前缀。续跑复用/记录是主干专属策略，留在调用侧：
// 返回 nil=失败降级（占位已入账），非 nil=成功报告。
func (e *Engine) runAgentNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *contract.ChainRunState, node agents.ChainStep, path string, arts []protocol.Report, degradedWhy string) (*protocol.Report, error) {
	instruction := chainRender(node.Instruction, st, sess.Host)
	// 钉扎技能（spec 2026-09-30-chain-skill-pin）：钉了=该步强制 static 注入技能全文；
	// instruction 留空时兜底一句按技能执行（RunRequest.Instruction 非空是协议基线）。
	// 技能缺失已在装载/保存期校验，运行期漂移由 runner 跳过注入回落自由委派（链节点
	// 事件仍带技能名可审计）。
	var pinned []string
	pubExtra := map[string]any{}
	if node.Skill != nil && node.Skill.Name != "" {
		pinned = []string{node.Skill.Name}
		pubExtra["skill"] = node.Skill.Name
		if strings.TrimSpace(instruction) == "" {
			instruction = "按钉扎技能 " + node.Skill.Name + " 的操作流程执行"
		}
	}
	e.pubChainNode(sess, st, path, "agent", "running", pubExtra)
	_, rep, err := e.RunAgentStep(ctx, sess, topID, st.NextSeq(), st.ChainSlug, node.Agent, "readonly", instruction, 2, arts, contract.WithPinnedSkills(pinned))
	if err != nil || rep == nil {
		dr := rpt.DegradedReport(node.Agent, ekiterrors.Newf("%s: %v", degradedWhy, err))
		st.Append(&dr)
		e.pubChainNode(sess, st, path, "agent", "failed", nil)
		metrics.ObserveChainNode("agent", "degraded")
		// 回传原始错误：图模型的节点级重试要按 error 链判瞬态（toolfail 分类），
		// 拿到的是 error 而不是被降级报告包过的文本——文本判定的误伤代价是
		// 白等一轮退避（≈62s 串行卡死）。
		return nil, err
	}
	st.Append(rep)
	e.pubChainNode(sess, st, path, "agent", "succeeded", pubExtra)
	metrics.ObserveChainNode("agent", "succeeded")
	return rep, nil
}

// append 记录节点产出（报告类节点更新 last 判定域；tool/notify 也产报告供聚合）。

// runApprovalNode 链内人工闸门：提请→等决策→收尾（生命周期骨架统一走 runApprovalGate，
// 与 plan 提审同一管线；waiting 迁移同提审路径取严格口径）。批准=继续跑链（不是执行
// 任何命令）；驳回/超时=链终止（余下节点 skip）；等待失败（取消/停机）骨架内已脱离
// ctx 收尾防搁浅。
func (e *Engine) runApprovalNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *contract.ChainRunState, node agents.ChainStep, path string) (bool, error) {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.NextSeq(), AgentSlug: st.ChainSlug, StepType: "approval", Depth: 2, Status: stepCreated}
	// 闸门计划=纯问语（无 Recommendation → 无 token/无执行面）；risk 取最低档 1。
	// RequestType=chain_gate（2026-09-28 冲突审计真冲突 3 收口）：审批行的授权键此前取
	// plan.RequestType 为空串，带「同类授权」scope 批准时 GrantSessionSame 空键 400（决策
	// 已落库但 API 报错）；补上后 chain_gate 自成授权键，同类闸门可一键放行。
	gatePlan := &protocol.Report{
		AgentName: st.ChainSlug, Domain: "人工闸门",
		Symptom: SymptomLine(sess.Host, st.Input),
		// ⭐ 出站脱敏（批次四百三十五，兑现 spec §5.7「出站文案前过 logredact」）：
		// 闸门文案进审批单（= 出站到 IM/控制台），而它可能内联了上游变量值
		// （工具输出/模型文本里可能含凭据）⇒ 不脱敏就是密钥外泄面。
		Conclusion:  redactOutbound(chainRender(node.Prompt, st, sess.Host)),
		Confidence:  protocol.ConfidenceMedium,
		Summary:     "链内人工闸门：批准=继续跑链（不执行任何命令）",
		Scope:       "in",
		RequestType: "chain_gate",
	}
	out, err := e.c.Planner().RunApprovalGate(ctx, sess, contract.ApprovalGateSpec{
		Step: step, Slug: st.ChainSlug, Plan: gatePlan, Risk: 1,
		RequestType: "chain_gate",
		AfterSubmit: func(approvalID string) {
			e.c.Publisher().Pub(sess.SessionID, sess.CaseID, &step.ID, eventbus.EventChainGateRequested, "info",
				map[string]any{"chain": st.ChainSlug, "path": path, "approval_id": approvalID, "prompt": gatePlan.Conclusion})
			e.pubChainNode(sess, st, path, "approval", "waiting", map[string]any{"approval_id": approvalID})
			// 会话授权消费（审查 P1-3 收口）：批准链闸门时授过「同类（chain_gate）/
			// 全部放行」→ 后续闸门系统代批自动放行；risk=1 恒 <4。
			e.c.Planner().ConsumeSessionGrant(ctx, sess, approvalID, "chain_gate", 1)
		},
	})
	if err != nil {
		return false, err
	}
	switch out.Status {
	case model.ApprovalApproved:
		e.pubChainNode(sess, st, path, "approval", "approved", nil)
		metrics.ObserveChainNode("approval", "succeeded")
		return true, nil
	case model.ApprovalRejected:
		st.Aborted = "人工闸门驳回，链终止（余下节点未执行）"
		e.pubChainNode(sess, st, path, "approval", "rejected", nil)
		metrics.ObserveChainNode("approval", "rejected")
		return false, nil
	default: // expired：deny by default
		st.Aborted = "人工闸门超时未决（deny by default），链终止"
		e.pubChainNode(sess, st, path, "approval", "expired", nil)
		metrics.ObserveChainNode("approval", "expired")
		return false, nil
	}
}

// runExecuteNode 链内预置处置（spec §14）：把模板预置的命令送入平台唯一治理管线
// （submitForApproval：风险评估→审批闸门→一次性凭据执行→post-verify——LLM 生成方案与
// 链预置方案同一条法律）。总闸 ChainAllowExecute 关闭/黑名单/主机缺失 → 降级留痕不阻塞
// 链；驳回 → 链终止（预置方案无「修订重提」语义——自动改写作者命令是不可接受的意外）。
func (e *Engine) runExecuteNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *contract.ChainRunState, node agents.ChainStep, path string) (bool, error) {
	step, createErr, startErr := e.startChainStep(ctx, sess, topID, st.NextSeq(), st.ChainSlug, "execute")
	if createErr != nil {
		return false, ekiterrors.Wrap(createErr, "execute 节点建行失败")
	}
	stepID := step.ID
	if startErr != nil {
		return false, ekiterrors.Wrap(startErr, "execute 节点启动失败")
	}
	block := func(reason string) {
		_, _ = repo.SetStepError(ctx, e.c.Deps().DB, stepID, reason)
		_, _ = repo.TransitionStep(ctx, e.c.Deps().DB, stepID, stepRunning, stepSkipped)
		e.c.Publisher().Pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventChainExecuteBlocked, "warn",
			map[string]any{"chain": st.ChainSlug, "reason": reason})
		e.pubChainNode(sess, st, path, "execute", "blocked", nil)
		e.c.Publisher().StepFinished(sess.SessionID, sess.CaseID, stepID, st.ChainSlug, stepSkipped)
		metrics.ObserveChainNode("execute", "blocked")
		dr := rpt.DegradedReport(st.ChainSlug, ekiterrors.Newf("预置处置被拦: %s", reason))
		st.Append(&dr)
	}
	// 总闸：平台不开闸，模板写了也不跑（观测有损原则——降级留痕，链继续）。
	if !e.c.Deps().ChainAllowExecute {
		block("平台未开启链内执行（conf chain.allow_execute）")
		return true, nil
	}
	// 黑名单前置到提审前（与方案面同法：审批通过后才拦会白费整轮审批+凭据核销）。
	if dangerous := executors.ScreenSteps(node.Steps); len(dangerous) > 0 {
		block(fmt.Sprintf("预置命令命中灾难命令黑名单: %v", dangerous))
		return true, nil
	}
	// 目标机防线：空 host 会使命令静默落在服务本机（与方案面同一防线，只读不受此限）。
	if strings.TrimSpace(sess.Host) == "" {
		block("会话未指定目标主机，拒绝执行（防止命令静默落在服务本机）")
		return true, nil
	}
	// 预置方案：request_type 固定 tune（作者不能自封 L4 类目）；高危内容靠黑名单/
	// change-control 只升不降/MCP safety 门兜底。命令文本已随审批固化，不经 LLM。
	plan := &protocol.Report{
		AgentName: st.ChainSlug, Domain: "链预置处置",
		Symptom: SymptomLine(sess.Host, st.Input),
		// ⭐ 出站脱敏（同上：处置理由进审批单，可能内联上游变量值）。
		Conclusion: redactOutbound(chainRender(node.Reason, st, sess.Host)),
		Recommendation: &protocol.Rec{Action: protocol.ActionTune,
			Steps: protocol.StringList(node.Steps), RequiresExecution: true, RequiresApproval: true},
		RequestType: "tune",
		Rollback:    chainRender(node.Rollback, st, sess.Host),
		Confidence:  protocol.ConfidenceMedium,
		Summary:     "链内预置处置（必经审批闸门）",
		Scope:       "in",
	}
	status, note, final, err := e.c.Planner().SubmitForApproval(ctx, sess, plan, step)
	if err != nil {
		// 提审失败路径历史上就未上报节点指标（独立复核逐调用点核对 HEAD 确认），
		// observe 留空保持原样，不借收口之机补齐——补了会改指标面板的计数口径。
		e.settleChainNode(ctx, sess, st, stepID, path, "execute",
			stepRunning, stepFailed, "", "预置处置提审失败: "+err.Error(), "", "")
		return false, err
	}
	switch status {
	case model.ApprovalApproved:
		if final != nil {
			if raw, err := json.Marshal(final); err == nil {
				_ = repo.SetStepReport(ctx, e.c.Deps().DB, stepID, raw)
			}
			st.Append(final)
		}
		e.settleChainNode(ctx, sess, st, stepID, path, "execute",
			stepRunning, stepSucceeded, "", "", "succeeded", "")
	case model.ApprovalRejected:
		st.Aborted = "链内预置处置被驳回（" + strings.TrimSpace(note) + "），链终止"
		// 环节行按状态机收敛 failed，画布显式区分 rejected（前端渲染被驳回态）。
		e.settleChainNode(ctx, sess, st, stepID, path, "execute",
			stepRunning, stepFailed, "", st.Aborted, "rejected", "rejected")
	}
	return false, nil
}

// chainLowest 报告集中置信度最低者（high>medium>low；白名单外的值按最低档兜底——
// 木桶语义下「未知」绝不能冒充最高；平手取先出现者——分支序）。
func chainLowest(reports []protocol.Report) *protocol.Report {
	rank := map[string]int{protocol.ConfidenceHigh: 0, protocol.ConfidenceMedium: 1, protocol.ConfidenceLow: 2}
	rankOf := func(r *protocol.Report) int {
		if v, ok := rank[strings.ToLower(r.Confidence)]; ok {
			return v
		}
		return len(rank) // 未知值 > low：按最低档参与木桶
	}
	var low *protocol.Report
	for i := range reports {
		r := &reports[i]
		if low == nil || rankOf(r) > rankOf(low) {
			low = r
		}
	}
	return low
}

// runNotifyNode 通知节点：有损推送——未配置/失败一律降级留痕，绝不阻塞链。
func (e *Engine) runNotifyNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *contract.ChainRunState, node agents.ChainStep, path string) {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.NextSeq(), AgentSlug: st.ChainSlug, StepType: "notify", Depth: 2, Status: stepCreated}
	if err := repo.CreateStep(ctx, e.c.Deps().DB, step); err != nil {
		e.c.Logf("notify 节点建行失败: %v", err)
		return
	}
	stepID := step.ID
	// ⭐ 出站脱敏（同上：通知文案推 webhook = 真出站到外部系统）。
	text := redactOutbound(chainRender(node.Message, st, sess.Host))
	sent := false
	if e.c.Deps().ChainNotify != nil {
		sent = e.c.Deps().ChainNotify(st.ChainSlug, text)
	}
	if sent {
		e.settleChainNode(ctx, sess, st, stepID, path, "notify",
			stepCreated, stepSucceeded, "", "", "succeeded", "")
		return
	}
	// notify-skipped 是 notify 节点特有的额外留痕（收口只覆盖共有的终态四步），须排在
	// 节点终态事件之前——前端先见「通知没发出去」再看节点态。
	// **已知副作用（独立复核标出，据实记录）**：收口把「写错误 + 迁移终态」收进了同一
	// 函数，无法插在中间，故该事件现在早于这两处写库（原为写库之后）。事件流内部的
	// 相对次序（notify-skipped → step_finished → chain_node）未变，写库也仍在本轮链
	// 执行返回前完成；但**收到该事件即查库的读方会看到环节行仍是 created 而非
	// skipped**。前端消费走事件流不查库，故当前无实际影响——若将来出现事件触发的
	// 同步读库消费方，此处需把写库拆回调用点。
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventChainNotifySkipped, "warn",
		map[string]any{"chain": st.ChainSlug, "reason": "webhook 未配置或发送失败"})
	e.settleChainNode(ctx, sess, st, stepID, path, "notify",
		stepCreated, stepSkipped, "", "通知未发送（webhook 未配置或发送失败）", "degraded", "")
}

// redactOutbound 出站文案脱敏（批次四百三十五）。
//
// ⭐ 为什么在**节点执行器这一层**做（而不是各调用点各自脱敏）：
// 出站点有三条（approval 文案 / execute 理由 / notify 消息），漏一条就是漏一个
// 密钥外泄面 ⇒ 收成一个助手，三处**同款调用**（口径一致，将来加出站点只需加一行）。
//
// ⭐ 为什么用模式化 `logredact.Redact`（而非 `RedactSecrets` 需已知确切值）：
// 出站文案里的凭据形态**未知**（来自上游工具输出/模型文本）⇒ 只能按模式打码。
//
// 范围：只动**出站**文案；进模型（instruction）走的是数据区围栏（不是脱敏——
// 脱敏会改变模型看到的事实，而围栏只隔离「是不是指令」）。两者职责不同，别混。
func redactOutbound(s string) string {
	if s == "" {
		return s
	}
	return logredact.Redact(s)
}

// ─── 判定与渲染 ───
