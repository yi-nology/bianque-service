package scheduler

// 诊断链 v2 节点执行器（spec 2026-09-18-chain-v2-workflow §6）。
// 节点五类：agent（复用 runAgentStep）/ tool（MCP 只读直调）/ condition（确定性分支）/
// approval（人工闸门，整段复用 plan.go 的 Gate 内联模式）/ notify（有损推送不阻塞）。
// 铁律：链节点永不直接产生写操作；分支判定是代码不是 LLM；失败降级留痕不阻塞（approval 除外）。

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"strings"

	syncx "github.com/oekit/concurrency/syncx"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/executors"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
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

	// 断点续跑面（批次三十八）：resume=path→已完成节点凭据（首轮运行恒空表），
	// resumeRow=锚点行（首个只读节点成功时才落库，崩溃后保留供同链同输入重跑复用）。
	resume    map[string]*repo.ChainResumeNode
	resumeRow *model.ChainResume
}

func (st *chainRunState) nextSeq() int { st.seq++; return st.seq }

// pubChainNode 链节点执行留痕（chain_node 事件）：path 与控制台画布节点 id 同构
// （"2"=主干第 3 步 / "2/then/0"=条件命中分支 / "3/branch/1/0"=并行分支），会话页
// 运行时拓扑据此把执行状态高亮回画布。status 与 CaseStep 终态同词表
// （succeeded/failed/skipped）+ 闸门扩展（running/waiting/approved/rejected/expired/blocked）。
func (s *Scheduler) pubChainNode(sess *model.Session, st *chainRunState, path, nodeType, status string, extra map[string]any) {
	payload := map[string]any{"chain": st.chainSlug, "path": path, "node_type": nodeType, "status": status}
	for k, v := range extra {
		payload[k] = v
	}
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventChainNode, "info", payload)
}

// execChainSteps 先序执行一段节点（condition 命中分支递归，嵌套 condition 自二期三批
// 解禁——引擎本就递归）；返回是否出错（闸门驳回不算错——记入 st.aborted 由调用方收口）。
// prefix 为本段节点的路径前缀（""=主干；"1/then/"=节点 1 命中分支；"3/branch/0/"=并行分支）。
func (s *Scheduler) execChainSteps(ctx context.Context, sess *model.Session, topID *uint64,
	steps []agents.ChainStep, st *chainRunState, prefix string) error {
	for i, node := range steps {
		path := prefix + fmt.Sprintf("%d", i)
		if st.aborted != "" { // 链已终止：余下节点（含分支/并行子图内）逐个 skip 留痕
			if agents.ChainStepType(node) == "parallel" {
				for bi, br := range node.Branches {
					s.markBranchSkipped(ctx, sess, topID, st, br.Steps, fmt.Sprintf("%s/branch/%d/", path, bi))
				}
			} else {
				s.skipChainNode(ctx, sess, topID, st, node, path)
			}
			continue
		}
		switch agents.ChainStepType(node) {
		case "agent":
			// 断点续跑复用（批次三十八）：path+ref 双重比对命中 → 直接采信上一轮报告，
			// 不建环节行不烧 LLM；画布以 reused 标记留痕。
			if s.resumeReplay(sess, st, path, node.Agent, "agent") {
				continue
			}
			// 模板渲染带 sess.Host：与并行分支/execute/approval 同一 {{host}} 语义
			//（此前主干传空串，模板作者在主干用 {{host}} 会拿到残句——2026-09-21 审计）。
			// 续跑记录是主干专属策略：成功报告回传后落 resume。
			if rep := s.runAgentNode(ctx, sess, topID, st, node, path, st.chain, "链步骤失败"); rep != nil {
				s.recordChainResume(sess, st, path, node.Agent, rep)
			}
		case "tool":
			if s.resumeReplay(sess, st, path, node.Tool, "tool") {
				continue
			}
			rep := s.runToolNode(ctx, sess, topID, st, node, path)
			st.append(rep)
			if !isPlaceholder(*rep) { // 失败降级占位不作续跑进度（deny-by-default）
				s.recordChainResume(sess, st, path, node.Tool, rep)
			}
		case "condition":
			s.runConditionNode(ctx, sess, topID, st, node, path)
		case "parallel":
			s.runParallelNode(ctx, sess, topID, st, node, path)
		case "approval":
			if _, err := s.runApprovalNode(ctx, sess, topID, st, node, path); err != nil {
				return err // 取消/停机等：上抛给 runPackChain 按既有错误路径收口
			}
			// 驳回/超时：st.aborted 已置，下一轮循环按其统一 skip 余下节点
		case "execute":
			if err := s.runExecuteNode(ctx, sess, topID, st, node, path); err != nil {
				return err
			}
		case "notify":
			s.runNotifyNode(ctx, sess, topID, st, node, path)
		default: // 校验层已拦；防御兜底按降级记
			dr := degradedReport(st.chainSlug, fmt.Errorf("未知节点类型 %q", node.Type))
			st.append(&dr)
		}
	}
	return nil
}

// runAgentNode agent 节点共用执行器（主干与并行分支此前两处逐字复制，仅降级文案与
// artifacts 视野不同，2026-10-04 收口）：渲染→钉扎技能→running 留痕→runAgentStep→
// 成败落账+指标。arts=本次调用的 artifacts 视野（主干=实时 st.chain；并行分支=预分配
// 只读快照）；degradedWhy=降级文案前缀。续跑复用/记录是主干专属策略，留在调用侧：
// 返回 nil=失败降级（占位已入账），非 nil=成功报告。
func (s *Scheduler) runAgentNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep, path string, arts []protocol.Report, degradedWhy string) *protocol.Report {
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
	s.pubChainNode(sess, st, path, "agent", "running", pubExtra)
	_, rep, err := s.runAgentStep(ctx, sess, topID, st.nextSeq(), st.chainSlug, node.Agent, "readonly", instruction, 2, arts, withPinnedSkills(pinned))
	if err != nil || rep == nil {
		dr := degradedReport(node.Agent, fmt.Errorf("%s: %v", degradedWhy, err))
		st.append(&dr)
		s.pubChainNode(sess, st, path, "agent", "failed", nil)
		metrics.ObserveChainNode("agent", "degraded")
		return nil
	}
	st.append(rep)
	s.pubChainNode(sess, st, path, "agent", "succeeded", pubExtra)
	metrics.ObserveChainNode("agent", "succeeded")
	return rep
}

// append 记录节点产出（报告类节点更新 last 判定域；tool/notify 也产报告供聚合）。
func (st *chainRunState) append(rep *protocol.Report) {
	st.chain = append(st.chain, *rep)
	st.last = rep
}

// runApprovalNode 链内人工闸门：提请→等决策→收尾（生命周期骨架统一走 runApprovalGate，
// 与 plan 提审同一管线；waiting 迁移同提审路径取严格口径）。批准=继续跑链（不是执行
// 任何命令）；驳回/超时=链终止（余下节点 skip）；等待失败（取消/停机）骨架内已脱离
// ctx 收尾防搁浅。
func (s *Scheduler) runApprovalNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep, path string) (bool, error) {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.nextSeq(), AgentSlug: st.chainSlug, StepType: "approval", Depth: 2, Status: stepCreated}
	// 闸门计划=纯问语（无 Recommendation → 无 token/无执行面）；risk 取最低档 1。
	// RequestType=chain_gate（2026-09-28 冲突审计真冲突 3 收口）：审批行的授权键此前取
	// plan.RequestType 为空串，带「同类授权」scope 批准时 GrantSessionSame 空键 400（决策
	// 已落库但 API 报错）；补上后 chain_gate 自成授权键，同类闸门可一键放行。
	gatePlan := &protocol.Report{
		AgentName: st.chainSlug, Domain: "人工闸门",
		Symptom:     symptomLine(sess.Host, st.input),
		Conclusion:  chainRender(node.Prompt, st, sess.Host),
		Confidence:  protocol.ConfidenceMedium,
		Summary:     "链内人工闸门：批准=继续跑链（不执行任何命令）",
		Scope:       "in",
		RequestType: "chain_gate",
	}
	out, err := s.runApprovalGate(ctx, sess, approvalGateSpec{
		step: step, slug: st.chainSlug, plan: gatePlan, risk: 1,
		requestType: "chain_gate",
		afterSubmit: func(approvalID string) {
			s.pub(sess.SessionID, sess.CaseID, &step.ID, eventbus.EventChainGateRequested, "info",
				map[string]any{"chain": st.chainSlug, "path": path, "approval_id": approvalID, "prompt": gatePlan.Conclusion})
			s.pubChainNode(sess, st, path, "approval", "waiting", map[string]any{"approval_id": approvalID})
			// 会话授权消费（审查 P1-3 收口）：批准链闸门时授过「同类（chain_gate）/
			// 全部放行」→ 后续闸门系统代批自动放行；risk=1 恒 <4。
			s.consumeSessionGrant(ctx, sess, approvalID, "chain_gate", 1)
		},
	})
	if err != nil {
		return false, err
	}
	switch out.status {
	case model.ApprovalApproved:
		s.pubChainNode(sess, st, path, "approval", "approved", nil)
		metrics.ObserveChainNode("approval", "succeeded")
		return true, nil
	case model.ApprovalRejected:
		st.aborted = "人工闸门驳回，链终止（余下节点未执行）"
		s.pubChainNode(sess, st, path, "approval", "rejected", nil)
		metrics.ObserveChainNode("approval", "rejected")
		return false, nil
	default: // expired：deny by default
		st.aborted = "人工闸门超时未决（deny by default），链终止"
		s.pubChainNode(sess, st, path, "approval", "expired", nil)
		metrics.ObserveChainNode("approval", "expired")
		return false, nil
	}
}

// runExecuteNode 链内预置处置（spec §14）：把模板预置的命令送入平台唯一治理管线
// （submitForApproval：风险评估→审批闸门→一次性凭据执行→post-verify——LLM 生成方案与
// 链预置方案同一条法律）。总闸 ChainAllowExecute 关闭/黑名单/主机缺失 → 降级留痕不阻塞
// 链；驳回 → 链终止（预置方案无「修订重提」语义——自动改写作者命令是不可接受的意外）。
func (s *Scheduler) runExecuteNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep, path string) error {
	step, createErr, startErr := s.startChainStep(ctx, sess, topID, st.nextSeq(), st.chainSlug, "execute")
	if createErr != nil {
		return fmt.Errorf("execute 节点建行失败: %w", createErr)
	}
	stepID := step.ID
	if startErr != nil {
		return fmt.Errorf("execute 节点启动失败: %w", startErr)
	}
	block := func(reason string) {
		_, _ = repo.SetStepError(ctx, s.d().DB, stepID, reason)
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, stepRunning, stepSkipped)
		s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventChainExecuteBlocked, "warn",
			map[string]any{"chain": st.chainSlug, "reason": reason})
		s.pubChainNode(sess, st, path, "execute", "blocked", nil)
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, stepSkipped)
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
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, stepRunning, stepFailed)
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, stepFailed)
		s.pubChainNode(sess, st, path, "execute", "failed", nil)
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
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, stepRunning, stepSucceeded)
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, stepSucceeded)
		s.pubChainNode(sess, st, path, "execute", "succeeded", nil)
		metrics.ObserveChainNode("execute", "succeeded")
	case model.ApprovalRejected:
		st.aborted = "链内预置处置被驳回（" + strings.TrimSpace(note) + "），链终止"
		_, _ = repo.SetStepError(ctx, s.d().DB, stepID, st.aborted)
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, stepRunning, stepFailed)
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, stepFailed)
		s.pubChainNode(sess, st, path, "execute", "rejected", nil)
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
	st *chainRunState, node agents.ChainStep, path string) {
	s.pubChainNode(sess, st, path, "parallel", "running", nil)
	sizes := make([]int, len(node.Branches))
	total := 0
	for i, br := range node.Branches {
		sizes[i] = agents.FlattenChainSteps(br.Steps)
		total += sizes[i]
	}
	base := st.seq + 1
	st.seq += total                                     // 预分配序号段
	arts := append([]protocol.Report(nil), st.chain...) // 并行期 artifacts 只读快照
	// 按 index 写结果免锁的扇出骨架单源 syncx.FanIn。
	results := syncx.FanIn(len(node.Branches), func(i int) (out []protocol.Report) {
		br := node.Branches[i]
		// 分支 panic 就地收敛（与 runFanoutChild 同口径）：recoverPanic 只护 HandleTask
		// 主协程，分支协程里 SDK 回调/事件载荷的 panic 不接住会打死进程；oekit
		// concurrency v0.4.0 的 FanIn 内部 GoSafe 兜底会把整支变空槽静默缺失——
		// 收敛为 degraded 占位保链完整，panic 值留痕（批三百四十三）。
		defer func() {
			if r := recover(); r != nil {
				s.logf("chain=%s 并行分支 %d panic 就地收敛: %v\n%s", st.chainSlug, i, r, debug.Stack())
				out = append(out, degradedReport(chainBranchSlug(br, i),
					fmt.Errorf("并行分支 panic: %v", r)))
			}
		}()
		// 分支本地状态：seq 从本分支预分配段起点递进；chain/last 均为分支私有，
		// FanIn 收齐后由主协程统一合并（并行期对主状态零写）。
		bst := &chainRunState{chainSlug: st.chainSlug, input: st.input, seq: base - 1}
		for k := 0; k < i; k++ {
			bst.seq += sizes[k]
		}
		for j, n := range br.Steps {
			npath := fmt.Sprintf("%s/branch/%d/%d", path, i, j)
			switch agents.ChainStepType(n) {
			case "agent":
				// 渲染/钉扎/留痕/指标与主干同一执行器（runAgentNode）：artifacts=并行前
				// 只读快照；续跑记录不作（分支内失败按 degraded 占位不阻塞他支）。
				s.runAgentNode(ctx, sess, topID, bst, n, npath, arts, "并行分支步骤失败")
			case "tool":
				bst.append(s.runToolNode(ctx, sess, topID, bst, n, npath))
			}
		}
		return bst.chain
	})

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
	s.pubChainNode(sess, st, path, "parallel", "succeeded", nil)
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventChainParallel, "info", map[string]any{
		"chain": st.chainSlug, "branches": branchNames(node.Branches),
	})
}

// chainBranchSlug 并行分支 panic 占位报告的标识 slug：分支首个 agent 节点，回退分支
// Name，再回退序号（degradedReport 只用于标识与聚合占位，不影响判定语义）。
func chainBranchSlug(br agents.ChainBranch, i int) string {
	for _, n := range br.Steps {
		if n.Agent != "" {
			return n.Agent
		}
	}
	if br.Name != "" {
		return br.Name
	}
	return fmt.Sprintf("branch-%d", i)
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

func branchNames(brs []agents.ChainBranch) []string {
	out := make([]string, 0, len(brs))
	for _, b := range brs {
		out = append(out, b.Name)
	}
	return out
}

// runNotifyNode 通知节点：有损推送——未配置/失败一律降级留痕，绝不阻塞链。
func (s *Scheduler) runNotifyNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep, path string) {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.nextSeq(), AgentSlug: st.chainSlug, StepType: "notify", Depth: 2, Status: stepCreated}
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
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, stepCreated, stepSucceeded)
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, stepSucceeded)
		s.pubChainNode(sess, st, path, "notify", "succeeded", nil)
		metrics.ObserveChainNode("notify", "succeeded")
		return
	}
	_, _ = repo.SetStepError(ctx, s.d().DB, stepID, "通知未发送（webhook 未配置或发送失败）")
	_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, stepCreated, stepSkipped)
	s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventChainNotifySkipped, "warn",
		map[string]any{"chain": st.chainSlug, "reason": "webhook 未配置或发送失败"})
	s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, st.chainSlug, stepSkipped)
	s.pubChainNode(sess, st, path, "notify", "skipped", nil)
	metrics.ObserveChainNode("notify", "degraded")
}

// ─── 判定与渲染 ───
