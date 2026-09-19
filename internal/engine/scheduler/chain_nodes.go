package scheduler

// 诊断链 v2 节点执行器（spec 2026-09-18-chain-v2-workflow §6）。
// 节点五类：agent（复用 runAgentStep）/ tool（MCP 只读直调）/ condition（确定性分支）/
// approval（人工闸门，整段复用 plan.go 的 Gate 内联模式）/ notify（有损推送不阻塞）。
// 铁律：链节点永不直接产生写操作；分支判定是代码不是 LLM；失败降级留痕不阻塞（approval 除外）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/executors"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// chainRunState 单次链执行的可变状态（节点循环共享）。
type chainRunState struct {
	chainSlug string            // 链顶 slug（环节归属标签）
	input     string            // 会话输入原文（{{input}} 替换源 + keyword 判定域）
	chain     []protocol.Report // 产出报告的节点 artifacts（聚合/合议输入）
	last      *protocol.Report  // 最近一份产出报告（condition 判定域对象）
	seq       int               // 节点序号计数（含 skipped 留痕行）
	aborted   string            // 非空=链已被人工闸门终止（原因），余下节点全部 skip 留痕
}

func (st *chainRunState) nextSeq() int { st.seq++; return st.seq }

// execChainSteps 先序执行一段节点（condition 命中分支递归，嵌套 condition 自二期三批
// 解禁——引擎本就递归）；返回是否出错（闸门驳回不算错——记入 st.aborted 由调用方收口）。
func (s *Scheduler) execChainSteps(ctx context.Context, sess *model.Session, topID *uint64,
	steps []agents.ChainStep, st *chainRunState) error {
	for _, node := range steps {
		if st.aborted != "" { // 链已终止：余下节点（含分支/并行子图内）逐个 skip 留痕
			if agents.ChainStepType(node) == "parallel" {
				for _, br := range node.Branches {
					s.markBranchSkipped(ctx, sess, topID, st, br.Steps)
				}
			} else {
				s.skipChainNode(ctx, sess, topID, st, node)
			}
			continue
		}
		switch agents.ChainStepType(node) {
		case "agent":
			instruction := chainRender(node.Instruction, st, "")
			_, rep, err := s.runAgentStep(ctx, sess, topID, st.nextSeq(), st.chainSlug, node.Agent, "readonly", instruction, 2, st.chain)
			if err != nil || rep == nil {
				dr := degradedReport(node.Agent, fmt.Errorf("链步骤失败: %v", err))
				st.append(&dr)
				metrics.ObserveChainNode("agent", "degraded")
				continue
			}
			st.append(rep)
			metrics.ObserveChainNode("agent", "succeeded")
		case "tool":
			rep := s.runToolNode(ctx, sess, topID, st, node)
			st.append(rep)
		case "condition":
			s.runConditionNode(ctx, sess, topID, st, node)
		case "parallel":
			s.runParallelNode(ctx, sess, topID, st, node)
		case "approval":
			if _, err := s.runApprovalNode(ctx, sess, topID, st, node); err != nil {
				return err // 取消/停机等：上抛给 runPackChain 按既有错误路径收口
			}
			// 驳回/超时：st.aborted 已置，下一轮循环按其统一 skip 余下节点
		case "execute":
			if err := s.runExecuteNode(ctx, sess, topID, st, node); err != nil {
				return err
			}
		case "notify":
			s.runNotifyNode(ctx, sess, topID, st, node)
		default: // 校验层已拦；防御兜底按降级记
			dr := degradedReport(st.chainSlug, fmt.Errorf("未知节点类型 %q", node.Type))
			st.append(&dr)
		}
	}
	return nil
}

// append 记录节点产出（报告类节点更新 last 判定域；tool/notify 也产报告供聚合）。
func (st *chainRunState) append(rep *protocol.Report) {
	st.chain = append(st.chain, *rep)
	st.last = rep
}

// runConditionNode 确定性分支：判定+选路+未选分支 skip 留痕。无报告产出，不进聚合。
func (s *Scheduler) runConditionNode(ctx context.Context, sess *model.Session, topID *uint64, st *chainRunState, node agents.ChainStep) {
	take := evalChainWhen(*node.When, st.input, st.last)
	branch := "else"
	chosen := node.Else
	skipped := node.Then
	if take {
		chosen, skipped, branch = node.Then, node.Else, "then"
	}
	// 未命中分支整枝 skip 留痕（扁平遍历，每个节点一行——审计可数「没走哪条路」）
	s.markBranchSkipped(ctx, sess, topID, st, skipped)
	metrics.ObserveChainNode("condition", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventChainCondition, "info", map[string]any{
		"chain": st.chainSlug, "field": node.When.Field, "op": node.When.Op, "value": node.When.Value,
		"branch": branch, "confidence": confidenceString(st.last),
	})
	if len(chosen) > 0 {
		_ = s.execChainSteps(ctx, sess, topID, chosen, st) // 递归：分支节点与主干同一父环节
	}
}

// markBranchSkipped 未命中分支的节点逐个落 skipped 环节行（created→skipped 合法迁移）。
func (s *Scheduler) markBranchSkipped(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, branch []agents.ChainStep) {
	agents.WalkChainSteps(branch, func(node agents.ChainStep) {
		s.skipChainNode(ctx, sess, topID, st, node)
	})
}

// skipChainNode 单个未执行节点的 skip 留痕行。
func (s *Scheduler) skipChainNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep) {
	label := chainNodeLabel(node)
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.nextSeq(), AgentSlug: label, StepType: chainNodeTypeOf(node), Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, step); err != nil {
		s.logf("链 skip 留痕建行失败: %v", err)
		return
	}
	if _, err := repo.TransitionStep(ctx, s.d().DB, step.ID, "created", "skipped"); err != nil {
		s.logf("链 skip 迁移失败: %v", err)
	}
	s.pubStepFinished(sess.SessionID, sess.CaseID, step.ID, label, "skipped")
	metrics.ObserveChainNode(chainStepTypeOf(node), "skipped")
}

// runToolNode MCP 只读工具直调（不经 LLM）：结果原文截断后作报告进链 artifacts。
// 工具引用形如 server.tool（server 名即 conf mcp.servers 键）；任何失败降级占位不阻塞。
func (s *Scheduler) runToolNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep) *protocol.Report {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.nextSeq(), AgentSlug: node.Tool, StepType: "readonly", Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, step); err != nil {
		dr := degradedReport(node.Tool, fmt.Errorf("工具节点建行失败: %v", err))
		return &dr
	}
	stepID := step.ID
	if _, err := repo.TransitionStep(ctx, s.d().DB, stepID, "created", "running"); err != nil {
		s.logf("工具节点启动迁移失败: %v", err)
	}
	fail := func(reason string) *protocol.Report {
		_, _ = repo.SetStepError(ctx, s.d().DB, stepID, reason)
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "running", "failed")
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, node.Tool, "failed")
		metrics.ObserveChainNode("tool", "degraded")
		dr := degradedReport(node.Tool, fmt.Errorf("%s", reason))
		return &dr
	}
	server, name, ok := splitChainToolRef(node.Tool)
	if !ok {
		return fail("工具引用非法（须 server.tool 形式）: " + node.Tool)
	}
	base, err := s.toolsForServer(ctx, server, []string{name})
	if err != nil {
		return fail("取 MCP 工具失败: " + err.Error())
	}
	inv, ok := base.(tool.InvokableTool)
	if !ok {
		return fail("工具不可调用（非 InvokableTool）: " + node.Tool)
	}
	args := map[string]any{}
	for k, v := range node.Args {
		args[k] = chainRenderValue(v, st, sess.Host)
	}
	raw, _ := json.Marshal(args)
	out, err := runner.WithTimeoutFor(s.execTimeout(), inv).InvokableRun(ctx, string(raw))
	if err != nil {
		return fail("工具执行失败: " + err.Error())
	}
	text := protocol.UnwrapMCPText(out)
	_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "running", "succeeded")
	rawRep, _ := json.Marshal(map[string]any{"tool": node.Tool, "snippet": firstLineN(text, 400)})
	_ = repo.SetStepReport(ctx, s.d().DB, stepID, rawRep)
	s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, node.Tool, "succeeded")
	metrics.ObserveChainNode("tool", "succeeded")
	return &protocol.Report{
		AgentName: node.Tool, Domain: "工具采集",
		Symptom:    symptomLine(sess.Host, st.input),
		Conclusion: firstLineN(text, 600),
		Evidence: []protocol.Evidence{{Tool: node.Tool, Snippet: firstLineN(text, 400),
			Interpretation: "链内工具节点采集原文（未经 LLM 提炼）"}},
		Confidence: protocol.ConfidenceHigh,
		Summary:    "工具节点采集：" + node.Tool,
		Scope:      "in",
	}
}

// runApprovalNode 链内人工闸门：提请→等决策→收尾。批准=继续跑链（不是执行任何命令）；
// 驳回/超时=链终止（余下节点 skip）；等待失败（取消/停机）照 plan.go 脱离 ctx 收尾防搁浅。
func (s *Scheduler) runApprovalNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep) (bool, error) {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.nextSeq(), AgentSlug: st.chainSlug, StepType: "approval", Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, step); err != nil {
		return false, fmt.Errorf("闸门环节建行失败: %w", err)
	}
	stepID := step.ID
	if _, err := repo.TransitionStep(ctx, s.d().DB, stepID, "created", "running"); err != nil {
		return false, fmt.Errorf("闸门环节启动失败: %w", err)
	}
	if _, err := repo.TransitionStep(ctx, s.d().DB, stepID, "running", "waiting_approval"); err != nil {
		_, _ = repo.SetStepError(ctx, s.d().DB, stepID, "进入等待审批态失败")
		return false, fmt.Errorf("闸门环节进入等待态失败: %w", err)
	}
	// 闸门计划=纯问语（无 Recommendation → 无 token/无执行面）；risk 取最低档 1。
	gatePlan := &protocol.Report{
		AgentName: st.chainSlug, Domain: "人工闸门",
		Symptom:    symptomLine(sess.Host, st.input),
		Conclusion: chainRender(node.Prompt, st, sess.Host),
		Confidence: protocol.ConfidenceMedium,
		Summary:    "链内人工闸门：批准=继续跑链（不执行任何命令）",
		Scope:      "in",
	}
	approvalID, err := s.d().Gate.Submit(ctx, sess, step, gatePlan, 1, nil)
	if err != nil {
		return false, fmt.Errorf("提交链闸门失败: %w", err)
	}
	_, _ = repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, model.SessionRunning, model.SessionWaitingApproval)
	s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventApprovalRequested, "info",
		map[string]any{"approval_id": approvalID, "risk_level": 1, "request_type": "chain_gate", "host": sess.Host})
	s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventChainGateRequested, "info",
		map[string]any{"chain": st.chainSlug, "approval_id": approvalID, "prompt": gatePlan.Conclusion})

	status, _, _, err := s.d().Gate.AwaitDecision(ctx, approvalID)
	_, _ = repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning)
	if err != nil {
		dctx, dcancel := detachedCtx()
		defer dcancel()
		stepStatus := "failed"
		if context.Cause(ctx) == ErrUserCancelled {
			stepStatus = "cancelled"
		}
		_, _ = repo.SetStepError(dctx, s.d().DB, stepID, "等待闸门决策失败: "+err.Error())
		if _, terr := repo.TransitionStep(dctx, s.d().DB, stepID, "waiting_approval", stepStatus); terr != nil {
			s.logf("链闸门收尾迁移失败: approval=%s err=%v", approvalID, terr)
		}
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, stepStatus)
		return false, fmt.Errorf("等待链闸门决策失败: %w", err)
	}
	dctx, dcancel := detachedCtx()
	if _, terr := repo.TransitionStep(dctx, s.d().DB, stepID, "waiting_approval", approvalToStep(status)); terr != nil {
		s.logf("链闸门终态迁移失败: approval=%s status=%s err=%v", approvalID, status, terr)
	}
	dcancel()
	s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, approvalToStep(status))
	s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventApprovalDecided, "info",
		map[string]any{"approval_id": approvalID, "status": status})
	switch status {
	case model.ApprovalApproved:
		metrics.ObserveChainNode("approval", "succeeded")
		return true, nil
	case model.ApprovalRejected:
		st.aborted = "人工闸门驳回，链终止（余下节点未执行）"
		metrics.ObserveChainNode("approval", "rejected")
		return false, nil
	default: // expired：deny by default
		st.aborted = "人工闸门超时未决（deny by default），链终止"
		metrics.ObserveChainNode("approval", "expired")
		return false, nil
	}
}

// runExecuteNode 链内预置处置（spec §14）：把模板预置的命令送入平台唯一治理管线
// （submitForApproval：风险评估→审批闸门→一次性凭据执行→post-verify——LLM 生成方案与
// 链预置方案同一条法律）。总闸 ChainAllowExecute 关闭/黑名单/主机缺失 → 降级留痕不阻塞
// 链；驳回 → 链终止（预置方案无「修订重提」语义——自动改写作者命令是不可接受的意外）。
func (s *Scheduler) runExecuteNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep) error {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.nextSeq(), AgentSlug: st.chainSlug, StepType: "execute", Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, step); err != nil {
		return fmt.Errorf("execute 节点建行失败: %w", err)
	}
	stepID := step.ID
	if _, err := repo.TransitionStep(ctx, s.d().DB, stepID, "created", "running"); err != nil {
		return fmt.Errorf("execute 节点启动失败: %w", err)
	}
	block := func(reason string) {
		_, _ = repo.SetStepError(ctx, s.d().DB, stepID, reason)
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "running", "skipped")
		s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventChainExecuteBlocked, "warn",
			map[string]any{"chain": st.chainSlug, "reason": reason})
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, "skipped")
		metrics.ObserveChainNode("execute", "blocked")
		dr := degradedReport(st.chainSlug, fmt.Errorf("预置处置被拦: %s", reason))
		st.append(&dr)
	}
	// 总闸：平台不开闸，模板写了也不跑（观测有损原则——降级留痕，链继续）。
	if !s.d().ChainAllowExecute {
		block("平台未开启链内执行（conf chain.allow_execute）")
		return nil
	}
	// 黑名单前置到提审前（与方案面同法：审批通过后才拦会白费整轮审批+凭据核销）。
	if dangerous := executors.ScreenSteps(node.Steps); len(dangerous) > 0 {
		block(fmt.Sprintf("预置命令命中灾难命令黑名单: %v", dangerous))
		return nil
	}
	// 目标机防线：空 host 会使命令静默落在服务本机（与方案面同一防线，只读不受此限）。
	if strings.TrimSpace(sess.Host) == "" {
		block("会话未指定目标主机，拒绝执行（防止命令静默落在服务本机）")
		return nil
	}
	// 预置方案：request_type 固定 tune（作者不能自封 L4 类目）；高危内容靠黑名单/
	// change-control 只升不降/MCP safety 门兜底。命令文本已随审批固化，不经 LLM。
	plan := &protocol.Report{
		AgentName: st.chainSlug, Domain: "链预置处置",
		Symptom:    symptomLine(sess.Host, st.input),
		Conclusion: chainRender(node.Reason, st, sess.Host),
		Recommendation: &protocol.Rec{Action: protocol.ActionTune,
			Steps: protocol.StringList(node.Steps), RequiresExecution: true, RequiresApproval: true},
		RequestType: "tune",
		Rollback:    chainRender(node.Rollback, st, sess.Host),
		Confidence:  protocol.ConfidenceMedium,
		Summary:     "链内预置处置（必经审批闸门）",
		Scope:       "in",
	}
	status, note, final, err := s.submitForApproval(ctx, sess, plan, step)
	if err != nil {
		_, _ = repo.SetStepError(ctx, s.d().DB, stepID, "预置处置提审失败: "+err.Error())
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "running", "failed")
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, "failed")
		return err
	}
	switch status {
	case model.ApprovalApproved:
		if final != nil {
			if raw, err := json.Marshal(final); err == nil {
				_ = repo.SetStepReport(ctx, s.d().DB, stepID, raw)
			}
			st.append(final)
		}
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "running", "succeeded")
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, "succeeded")
		metrics.ObserveChainNode("execute", "succeeded")
	case model.ApprovalRejected:
		st.aborted = "链内预置处置被驳回（" + strings.TrimSpace(note) + "），链终止"
		_, _ = repo.SetStepError(ctx, s.d().DB, stepID, st.aborted)
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "running", "failed")
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, "failed")
		metrics.ObserveChainNode("execute", "rejected")
	}
	return nil
}

// runParallelNode 并行子图（spec §15.1）：goroutine+WaitGroup 并发跑各分支（照 faultChain
// 「按 index 写结果免锁」）；序号预分配（主状态 seq 一次性推进 ∑分支节点数，各分支在
// 预分配段内落行——并行期零共享写）；分支内仅 agent/tool（校验层把门），失败按 degraded
// 占位不阻塞他支。合并：分支报告按分支序追加；last=合并集中置信度最低者（木桶，平手取
// 分支序靠前者——后续 condition 判定域确定性可重放）。
func (s *Scheduler) runParallelNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep) {
	sizes := make([]int, len(node.Branches))
	total := 0
	for i, br := range node.Branches {
		sizes[i] = agents.FlattenChainSteps(br.Steps)
		total += sizes[i]
	}
	base := st.seq + 1
	st.seq += total                                     // 预分配序号段
	arts := append([]protocol.Report(nil), st.chain...) // 并行期 artifacts 只读快照
	results := make([][]protocol.Report, len(node.Branches))
	var wg sync.WaitGroup
	for i, br := range node.Branches {
		wg.Add(1)
		go func(i int, br agents.ChainBranch) {
			defer wg.Done()
			// 分支本地状态：seq 从本分支预分配段起点递进；chain/last 均为分支私有，
			// wg.Wait 后由主协程统一合并（并行期对主状态零写）。
			bst := &chainRunState{chainSlug: st.chainSlug, input: st.input, seq: base - 1}
			for k := 0; k < i; k++ {
				bst.seq += sizes[k]
			}
			for _, n := range br.Steps {
				switch agents.ChainStepType(n) {
				case "agent":
					_, rep, err := s.runAgentStep(ctx, sess, topID, bst.nextSeq(), st.chainSlug, n.Agent, "readonly", chainRender(n.Instruction, bst, sess.Host), 2, arts)
					if err != nil || rep == nil {
						dr := degradedReport(n.Agent, fmt.Errorf("并行分支步骤失败: %v", err))
						bst.append(&dr)
						metrics.ObserveChainNode("agent", "degraded")
						continue
					}
					bst.append(rep)
					metrics.ObserveChainNode("agent", "succeeded")
				case "tool":
					bst.append(s.runToolNode(ctx, sess, topID, bst, n))
				}
			}
			results[i] = bst.chain
		}(i, br)
	}
	wg.Wait()

	// 主协程合并：分支序追加 + last=木桶最低（确定性）。
	var merged []protocol.Report
	for _, rs := range results {
		merged = append(merged, rs...)
	}
	for i := range merged {
		st.append(&merged[i])
	}
	if low := chainLowest(merged); low != nil {
		st.last = low
	}
	metrics.ObserveChainNode("parallel", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventChainParallel, "info", map[string]any{
		"chain": st.chainSlug, "branches": branchNames(node.Branches),
	})
}

// chainLowest 报告集中置信度最低者（high>medium>low；平手取先出现者——分支序）。
func chainLowest(reports []protocol.Report) *protocol.Report {
	rank := map[string]int{protocol.ConfidenceHigh: 0, protocol.ConfidenceMedium: 1, protocol.ConfidenceLow: 2}
	var low *protocol.Report
	for i := range reports {
		r := &reports[i]
		if low == nil || rank[strings.ToLower(r.Confidence)] > rank[strings.ToLower(low.Confidence)] {
			low = r
		}
	}
	return low
}

func branchNames(brs []agents.ChainBranch) []string {
	out := make([]string, 0, len(brs))
	for _, b := range brs {
		out = append(out, b.Name)
	}
	return out
}

// runNotifyNode 通知节点：有损推送——未配置/失败一律降级留痕，绝不阻塞链。
func (s *Scheduler) runNotifyNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep) {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.nextSeq(), AgentSlug: st.chainSlug, StepType: "notify", Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, step); err != nil {
		s.logf("notify 节点建行失败: %v", err)
		return
	}
	stepID := step.ID
	text := chainRender(node.Message, st, sess.Host)
	sent := false
	if s.d().ChainNotify != nil {
		sent = s.d().ChainNotify(st.chainSlug, text)
	}
	if sent {
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "created", "succeeded")
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, "succeeded")
		metrics.ObserveChainNode("notify", "succeeded")
		return
	}
	_, _ = repo.SetStepError(ctx, s.d().DB, stepID, "通知未发送（webhook 未配置或发送失败）")
	_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "created", "skipped")
	s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventChainNotifySkipped, "warn",
		map[string]any{"chain": st.chainSlug, "reason": "webhook 未配置或发送失败"})
	s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, "skipped")
	metrics.ObserveChainNode("notify", "degraded")
}

// ─── 判定与渲染 ───

// evalChainWhen 条件判定（spec §3 判定域）：确定性、可重放；判定对象=最近一份产出报告。
func evalChainWhen(w agents.ChainWhen, input string, last *protocol.Report) bool {
	switch w.Field {
	case "confidence":
		val := ""
		if last != nil {
			val = strings.ToLower(last.Confidence)
		}
		return chainCmp(w.Op, val, w.Value)
	case "has_exec_advice":
		got := last != nil && last.Recommendation != nil && last.Recommendation.Action != protocol.ActionNone
		want := false
		if b, ok := w.Value.(bool); ok {
			want = b
		}
		return got == want
	case "keyword":
		hay := strings.ToLower(input)
		if last != nil {
			hay += " " + strings.ToLower(last.Summary)
		}
		for _, kw := range chainStringList(w.Value) {
			if kw != "" && strings.Contains(hay, strings.ToLower(kw)) {
				return true
			}
		}
		return false
	}
	return false
}

func chainCmp(op, got string, want any) bool {
	switch op {
	case "eq":
		return got == strings.ToLower(chainString(want))
	case "ne":
		return got != strings.ToLower(chainString(want))
	case "in":
		for _, v := range chainStringList(want) {
			if got == strings.ToLower(v) {
				return true
			}
		}
		return false
	}
	return false
}

func chainString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func chainStringList(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{t}
	}
	return nil
}

// chainRender 模板渲染：{{input}}/{{host}}/{{summary}}（summary=最近报告摘要；无则空串）。
func chainRender(tpl string, st *chainRunState, host string) string {
	r := strings.NewReplacer(
		"{{input}}", st.input,
		"{{host}}", host,
		"{{summary}}", summaryOf(st.last),
	)
	return r.Replace(tpl)
}

func chainRenderValue(v any, st *chainRunState, host string) any {
	if s, ok := v.(string); ok {
		return chainRender(s, st, host)
	}
	return v
}

func summaryOf(rep *protocol.Report) string {
	if rep == nil {
		return ""
	}
	return rep.Summary
}

func confidenceString(rep *protocol.Report) string {
	if rep == nil {
		return ""
	}
	return rep.Confidence
}

// splitChainToolRef "server.tool" → (server, tool)；server 名允许含点（取首个点分段——
// conf mcp.servers 键与工具真名的现有命名下，工具真名不含点）。
func splitChainToolRef(ref string) (server, name string, ok bool) {
	i := strings.Index(ref, ".")
	if i <= 0 || i == len(ref)-1 {
		return "", "", false
	}
	return ref[:i], ref[i+1:], true
}

// chainNodeLabel skip 留痕行的展示标签（时间线可读性优先）。
func chainNodeLabel(node agents.ChainStep) string {
	switch agents.ChainStepType(node) {
	case "agent":
		return node.Agent
	case "tool":
		return node.Tool
	default:
		return "chain:" + agents.ChainStepType(node)
	}
}

func chainNodeTypeOf(node agents.ChainStep) string {
	switch agents.ChainStepType(node) {
	case "approval":
		return "approval"
	case "notify":
		return "notify"
	case "execute":
		return "execute"
	default:
		return "readonly"
	}
}

func chainStepTypeOf(node agents.ChainStep) string { return agents.ChainStepType(node) }

// firstLineN 截前 N 字符（与 realrun 同语义的工具输出截断）。
func firstLineN(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
