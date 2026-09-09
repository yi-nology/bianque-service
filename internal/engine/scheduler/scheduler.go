package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"gorm.io/gorm"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/agentkit/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/executors"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/strutil"
)

// Logger 调度器最小日志面（logx.Logger 的子集；nil = 静默）。
type Logger interface {
	Errorf(format string, args ...any)
	Warnf(format string, args ...any)
}

// ApprovalGate 审批闸门抽象（service/approval_svc 实现，PHASE1_PLAN §5）。
type ApprovalGate interface {
	// Submit 创建审批单并注册超时撤销任务（token 在 approve 时才签发，§5.2）。
	Submit(ctx context.Context, sess *model.Session, step *model.CaseStep, plan *protocol.Report, riskLevel int, llmAssessment json.RawMessage) (approvalID string, err error)
	// AwaitDecision 阻塞等待决策（含超时置 expired）；返回终态（approved|rejected|expired）、token 与决策备注。
	AwaitDecision(ctx context.Context, approvalID string) (status, token, note string, err error)
	// ConsumeToken 一次性核销执行凭据；false = 凭据不可信，调用方必须拒绝执行。
	ConsumeToken(ctx context.Context, approvalID, token string) (bool, error)
	// HasSamePlanHash 该案例是否已提交过相同方案哈希（防驳回后原样重提）。
	HasSamePlanHash(ctx context.Context, caseID, planHash string) (bool, error)
}

// Deps 调度器依赖。
type Deps struct {
	DB         *gorm.DB
	Reg        *agents.Registry
	Guard      *dispatch.Guard
	Runner     *runner.Runner
	Bus        *eventbus.Bus
	Intent     *IntentRouter
	Gate       ApprovalGate
	Pool       *agentkitmcp.Pool // 真执行用（RealRun 取 shell_execute）；nil 时回退 dry-run
	Log        Logger            // 可选；事件落库失败/panic 等引擎侧告警出口
	InstanceID string            // 副本标识（恢复扫描只回收本副本/无主会话；standalone=hostname）
}

// Scheduler 确定性编排器（混合双面之编排面——编排必须是代码）。
type Scheduler struct {
	deps Deps

	mu      sync.Mutex
	cancels map[string]context.CancelCauseFunc // 运行中会话的协作式取消句柄（Cancel API 用，带取消原因）
}

// New 构造。
func New(deps Deps) *Scheduler {
	return &Scheduler{deps: deps, cancels: map[string]context.CancelCauseFunc{}}
}

func (s *Scheduler) logf(format string, args ...any) {
	if s.deps.Log != nil {
		s.deps.Log.Errorf(format, args...)
	}
}

func (s *Scheduler) instanceID() string { return s.deps.InstanceID }

// detachedCtx 与编排生命周期无关的短超时写入上下文（取消/停机收敛路径的终态落库专用）。
func detachedCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// pub 引擎事件唯一出口：先同步落库 bq_event（拿自增 ID 作 SSE after 游标的唯一单调空间，
// 跨重启/跨副本成立），再广播到进程内总线（SSE/NATS/指标实时面）。
// 落库失败=审计事件丢失：响亮告警并放弃广播——宁可 SSE 少一帧，不可游标出现伪造 ID。
func (s *Scheduler) pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	// 载荷脱敏（落库与 SSE 同一出口）：工具参数/返回文本可能携带凭据。
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{
		SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: repo.MustPayload(payload), CreatedAt: time.Now(),
	}
	if err := repo.InsertEvent(ctx, s.deps.DB, &row); err != nil {
		s.logf("事件落库失败（已丢弃，不进 SSE/审计）: type=%s session=%s err=%v", typ, sessionID, err)
		return
	}
	s.deps.Bus.Broadcast(eventbus.Event{
		ID: row.ID, SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
	})
}

// ErrUserCancelled 用户经取消 API 触发的取消原因（WithCancelCause 区分于进程停机的 ctx 取消——
// 停机不落终态，running/waiting_approval 留给恢复循环按搁浅语义收敛）。
var ErrUserCancelled = errors.New("会话被用户取消")

// HandleTask 会话主循环：意图 → 路由 → 环节编排 → 审批等待 → 汇总渲染。
// 返回会话终态（succeeded|failed；"" = 未接手——会话已被他路认领或已取消）。
// panic 就地转失败收敛（进程存活）：编排代码 panic 此前会杀死整个服务，
// 正是"running 会话搁浅"的产生源之一。
func (s *Scheduler) HandleTask(ctx context.Context, sess *model.Session, input string) (finalStatus string, err error) {
	defer s.recoverPanic(ctx, sess)

	// 协作式取消：注册句柄（带取消原因）。用户取消与进程停机都表现为 ctx 中止，
	// 靠 Cause 区分收敛语义（见错误尾段）。
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	s.mu.Lock()
	s.cancels[sess.SessionID] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.cancels, sess.SessionID)
		s.mu.Unlock()
	}()

	db := s.deps.DB
	// 认领迁移：零行 = 已被他路接手（dispatcher 与创建方双跑守卫——迁移结果此前被丢弃，
	// 同一会话可能并发产出两套环节/审批单）或已被取消。未接手者不产出任何环节与事件。
	started, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, "created", "running")
	if err != nil {
		return "failed", err
	}
	if !started {
		return "", nil
	}
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionCreated, "info",
		map[string]any{"entry": sess.Entry, "host": sess.Host, "case_id": sess.CaseID})

	dec := s.deps.Intent.Classify(ctx, input)
	payload := map[string]any{
		"priority": dec.Priority, "target": dec.Target, "reason": dec.Reason, "source": dec.Source,
	}
	if dec.Question != "" {
		payload["question"] = dec.Question
	}
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventIntentRouted, "info", payload)

	var final *protocol.Report
	switch {
	case dec.Action == "clarify": // 消歧失败：反问用户，不做臆测派发
		final = &protocol.Report{
			AgentName:  "运维任务调度Agent",
			Domain:     "调度",
			Symptom:    "检测对象：" + sess.Host + "。" + input,
			Conclusion: dec.Question,
			Confidence: protocol.ConfidenceMedium,
			Summary:    "意图消歧：需澄清后继续",
			Scope:      "in",
		}
	case dec.Target == TargetFault:
		final, err = s.faultChain(ctx, sess, input, dec.WantPlan)
	case dec.Target == TargetPatrol:
		final, err = s.patrolFlow(ctx, sess, input)
	case dec.Target == TargetSelf: // P5 概念类：骨架给引导话术，Phase② 接 websearch 兜底
		final = &protocol.Report{
			AgentName:  "运维任务调度Agent",
			Domain:     "调度",
			Symptom:    "检测对象：无（概念类问题，不涉及主机）",
			Conclusion: "概念/操作方法类问题：骨架版本暂不接公开资料检索，请描述具体主机问题（如「检查本机内存」「检查 SSH 暴力破解风险」「需要 kill 占内存进程的修复方案」）",
			Confidence: protocol.ConfidenceMedium,
			Summary:    "P5 自答：引导话术",
			Scope:      "in",
		}
	default:
		// 路由数据驱动：其余已注册目标一律单 agent 直派。allow 边已在路由表启动校验期保证，
		// 新增专家只改注册表，此处无需新增分支。
		final, err = s.simpleAgentFlow(ctx, sess, dec.Target, input)
	}
	if err != nil {
		switch {
		case context.Cause(ctx) == ErrUserCancelled:
			// 用户取消：落 cancelled 终态（取消 API 已先行条件迁移，这里 0 行则尊重现终态）+ 取消报告。
			// 终态写入必须用脱离 ctx——编排 ctx 已取消，GORM 会直接中止查询，终态写不进去。
			dctx, dcancel := detachedCtx()
			defer dcancel()
			_, _ = repo.UpdateSessionStatus(dctx, db, sess.SessionID, "running", "cancelled")
			_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID,
				"## 会话已取消\n\n用户在编排过程中取消了会话。可注入新输入重新触发。")
			s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
				map[string]any{"status": "cancelled", "error": err.Error()})
			return "cancelled", ctx.Err()
		case ctx.Err() != nil:
			// 进程停机：不落终态、不写"失败"报告——running/waiting_approval 留给
			// RecoverInterrupted / RecoverApproved 按恢复语义收敛（恢复循环以事件静默判死）。
			return "", ctx.Err()
		}
		_ = repo.SetSessionFinalReport(ctx, db, sess.SessionID, "## 会话失败\n\n"+err.Error())
		_, _ = repo.UpdateSessionStatus(ctx, db, sess.SessionID, "running", "failed")
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": err.Error()})
		return "failed", err
	}
	// 用户取消若发生在最后一个 LLM/工具调用之后：流程会"成功"返回（如降级占位报告）——
	// 语义上已取消，不写成功报告/成功事件（降级内容会覆盖取消报告，succeeded 事件误导审计）。
	if context.Cause(ctx) == ErrUserCancelled {
		dctx, dcancel := detachedCtx()
		defer dcancel()
		_, _ = repo.UpdateSessionStatus(dctx, db, sess.SessionID, "running", "cancelled")
		_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID,
			"## 会话已取消\n\n用户在编排过程中取消了会话。可注入新输入重新触发。")
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
			map[string]any{"status": "cancelled"})
		return "cancelled", nil
	}
	_ = repo.SetSessionFinalReport(ctx, db, sess.SessionID, protocol.Render(final))
	_, _ = repo.UpdateSessionStatus(ctx, db, sess.SessionID, "running", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info", map[string]any{"status": "succeeded"})
	return "succeeded", nil
}

// recoverPanic 编排 panic 的就地收敛：报告/状态落终态 + 补审计事件，进程存活。
// 状态无条件迁 failed（from=""）：panic 点可能在任何迁移之前。
func (s *Scheduler) recoverPanic(ctx context.Context, sess *model.Session) {
	r := recover()
	if r == nil {
		return
	}
	perr := fmt.Errorf("编排内部错误(panic): %v", r)
	s.logf("session=%s %v\n%s", sess.SessionID, perr, debug.Stack())
	// panic 点 ctx 可能已取消（如工具层 panic 于取消竞态中）——终态写入用脱离 ctx 保证落库。
	dctx, dcancel := detachedCtx()
	defer dcancel()
	_ = repo.SetSessionFinalReport(dctx, s.deps.DB, sess.SessionID, "## 会话失败\n\n"+perr.Error())
	_, _ = repo.UpdateSessionStatus(dctx, s.deps.DB, sess.SessionID, "", "failed")
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": perr.Error()})
}

// Cancel 协作式取消运行中的会话：以 ErrUserCancelled 原因触发编排 ctx 中止
// （本副本注册表命中才算数）。返回 false = 会话不在本副本执行
// （cluster 下他副本编排中，或已结束/非运行态）。
func (s *Scheduler) Cancel(sessionID string) bool {
	s.mu.Lock()
	cancel := s.cancels[sessionID]
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel(ErrUserCancelled)
	return true
}

// simpleAgentFlow 单 agent 直派（ask-ops / security-assistant，P0/P4）。
func (s *Scheduler) simpleAgentFlow(ctx context.Context, sess *model.Session, slug, input string) (*protocol.Report, error) {
	_, report, err := s.runAgentStep(ctx, sess, nil, 1, "ops-scheduler", slug, "readonly", input, 1, nil)
	if err != nil {
		return nil, err
	}
	return report, nil
}

// runAgentStep 创建环节 → Guard 校验 → 派发（stub/llm）→ 协议校验 → 落报告。
// 派发被拒：返回错误（不转述不降级）；LLM 运行失败：降级低置信占位（不阻塞聚合、不编造）。
func (s *Scheduler) runAgentStep(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int, artifacts []protocol.Report) (*model.CaseStep, *protocol.Report, error) {

	db := s.deps.DB
	def, ok := s.deps.Reg.Get(slug)
	if !ok {
		return nil, nil, fmt.Errorf("未注册的 agent: %s", slug)
	}

	step := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: parent,
		Seq: seq, AgentSlug: slug, StepType: stepType, Depth: depth, Status: "created",
	}
	if err := repo.CreateStep(ctx, db, step); err != nil {
		return nil, nil, fmt.Errorf("创建环节失败: %w", err)
	}
	stepID := step.ID
	sid, cid := sess.SessionID, sess.CaseID

	// 权限即拓扑：不合法的派发在这里被物理拒绝。
	if err := s.deps.Guard.Assert(caller, slug, depth); err != nil {
		reason := "not_allowed"
		var deny *dispatch.DenyError
		if asDeny(err, &deny) {
			reason = deny.Reason
		}
		s.pub(sid, cid, &stepID, eventbus.EventDispatchDenied, "error", map[string]any{
			"caller": caller, "callee": slug, "depth": depth, "reason": reason,
			"policy": "权限即拓扑；不转述、不降级，如实告知",
		})
		_, _ = repo.SetStepError(ctx, db, stepID, err.Error())
		return step, nil, err
	}
	if _, err := repo.TransitionStep(ctx, db, stepID, "created", "running"); err != nil {
		return step, nil, fmt.Errorf("环节启动失败: %w", err)
	}
	s.pub(sid, cid, &stepID, eventbus.EventStepStarted, "info", map[string]any{"agent": slug, "depth": depth})

	var report *protocol.Report
	var runErr error
	switch def.Kind {
	case agents.KindStub:
		sr := StubReport(def.Name, stubDomain(slug))
		report = &sr
	case agents.KindLLM:
		report, runErr = s.deps.Runner.Run(ctx, runner.RunRequest{
			AgentSlug: slug, CaseID: cid, SessionID: sid, Depth: depth,
			Instruction: instruction, Host: sess.Host, Artifacts: artifacts,
			OnEvent: func(ev agentrun.Event) {
				// 执行过程全量可观测（bq_event / SSE）：思考 / 工具调用（含参数）/ 工具返回。
				switch ev.Type {
				case agentrun.EventReasoning:
					s.pub(sid, cid, &stepID, "reasoning", "info",
						map[string]any{"agent": slug, "text": strutil.Truncate(ev.Text, 2000)})
				case agentrun.EventToolCall:
					s.pub(sid, cid, &stepID, "tool_call", "info",
						map[string]any{"agent": slug, "tool": ev.Tool, "args": strutil.Truncate(ev.Args, 500)})
				case agentrun.EventToolResult:
					s.pub(sid, cid, &stepID, "tool_result", "info",
						map[string]any{"agent": slug, "tool": ev.Tool, "result": strutil.Truncate(ev.Text, 2000)})
				}
			},
			OnWarn: func(warns []string) {
				s.pub(sid, cid, &stepID, eventbus.EventReportValidated, "warn", map[string]any{"warns": warns})
			},
		})
	default:
		runErr = fmt.Errorf("%s: kind=%s 由调度器直接驱动，不经 runAgentStep", slug, def.Kind)
	}

	if runErr != nil {
		// 失败兜底：runner 内已重试 1 次；此处降级低置信占位（不编造、不阻塞其余域聚合）。
		s.pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn", map[string]any{"error": runErr.Error()})
		_, _ = repo.SetStepError(ctx, db, stepID, runErr.Error())
		dr := degradedReport(def.Name, runErr)
		report = &dr
	} else {
		raw, _ := json.Marshal(report)
		_ = repo.SetStepReport(ctx, db, stepID, raw)
		_, _ = repo.TransitionStep(ctx, db, stepID, "running", "succeeded")
		s.pub(sid, cid, &stepID, eventbus.EventReportValidated, "info",
			map[string]any{"agent": slug, "confidence": report.Confidence})
	}
	return step, report, nil
}

// faultChain 故障诊断链（确定性编排）：并行专业诊断 → N→1 聚合 → 方案 → 审批 → 执行 → 验证。
func (s *Scheduler) faultChain(ctx context.Context, sess *model.Session, input string, wantPlan bool) (*protocol.Report, error) {
	// ① 诊断环节（readonly；workflow/fault-diagnosis 作为聚合者）。
	diagStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: "workflow/fault-diagnosis", StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.deps.DB, diagStep); err != nil {
		return nil, fmt.Errorf("创建诊断环节失败: %w", err)
	}
	diagID := diagStep.ID
	_, _ = repo.TransitionStep(ctx, s.deps.DB, diagID, "created", "running")
	s.pub(sess.SessionID, sess.CaseID, &diagID, eventbus.EventStepStarted, "info", map[string]any{"agent": "workflow/fault-diagnosis"})

	type child struct{ slug, instruction string }
	children := []child{
		{"specialists/memory-analysis", input},
		{"specialists/io-analysis", input},
		{"specialists/network-analysis", input},
		{"platform/ask-ops", "采集与问题相关的性能快照、日志与进程事实：" + input},
	}
	results := make([]protocol.Report, len(children))
	var wg sync.WaitGroup
	for i, c := range children {
		wg.Add(1)
		go func(i int, c child) {
			defer wg.Done()
			_, rep, err := s.runAgentStep(ctx, sess, &diagID, i+1,
				"workflow/fault-diagnosis", c.slug, "readonly", c.instruction, 2, nil)
			if err != nil || rep == nil {
				results[i] = degradedReport(c.slug, fmt.Errorf("子环节失败: %v", err))
				return
			}
			results[i] = *rep
		}(i, c)
	}
	wg.Wait()

	diagReport := Aggregate("workflow/fault-diagnosis", results)
	diagReport.Symptom = "检测对象：" + sess.Host + "。" + input
	if raw, err := json.Marshal(diagReport); err == nil {
		_ = repo.SetStepReport(ctx, s.deps.DB, diagID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.deps.DB, diagID, "running", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &diagID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": diagReport.Confidence, "evidence": len(diagReport.Evidence)})

	// ② 日志时间线环节（故障链标配：时间线证据是根因/方案的公共输入）。
	chain := []protocol.Report{diagReport}
	if _, rep, err := s.runAgentStep(ctx, sess, &diagID, 5, "workflow/fault-diagnosis",
		"workflow/log-analysis", "readonly", "重建本案例相关事件时间线，提取错误级日志关键证据", 2, []protocol.Report{diagReport}); err == nil && rep != nil {
		chain = append(chain, *rep)
	}
	// ③ 根因环节（wantPlan 或已有可执行建议时执行：假设→证伪→定论）。
	hasExec := diagReport.Recommendation != nil && diagReport.Recommendation.Action != protocol.ActionNone
	if wantPlan || hasExec {
		if _, rep, err := s.runAgentStep(ctx, sess, &diagID, 6, "workflow/fault-diagnosis",
			"workflow/rootcause-analysis", "readonly", "基于诊断聚合与事件时间线定论根因（假设→证伪→定论）", 2, chain); err == nil && rep != nil {
			chain = append(chain, *rep)
		}
	}

	// ④ 方案环节判据 = 用户意图（wantPlan）或诊断给出可执行建议；只读分诊直接汇总。
	// （diagReport 自 ③ 起未再变化，hasExec 判据沿用。）
	if !wantPlan && !hasExec {
		return &diagReport, nil
	}
	plan, err := s.planAndApprove(ctx, sess, input, chain)
	if err != nil {
		return nil, err
	}
	// ⑤ 汇总：以方案为中心，附诊断证据。
	final := *plan
	final.Evidence = append(append([]protocol.Evidence{}, diagReport.Evidence...), plan.Evidence...)
	final.ExecutedSteps = append(diagReport.ExecutedSteps, plan.ExecutedSteps...)
	return &final, nil
}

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
		if attempt > 1 {
			dup, err := s.deps.Gate.HasSamePlanHash(ctx, sess.CaseID, planHash(plan))
			if err == nil && dup {
				return nil, fmt.Errorf("修订方案与驳回版本相同（plan_hash 一致），拒绝重提")
			}
		}

		// ② 风险评估环节（compliance/change-control LLM：独立评估，只升不降）。
		_, ccReport, ccErr := s.runAgentStep(ctx, sess, &planStep.ID, 3, "ops-scheduler",
			"compliance/change-control", "readonly", "对方案做独立风险评估（等级/影响面/失败概率/回退完整性）", 1, []protocol.Report{*plan})
		if ccErr != nil || ccReport == nil {
			return nil, fmt.Errorf("风险评估环节失败: %v", ccErr)
		}
		llmRisk := riskFromText(ccReport.Risk)
		if engineBase := riskLevel(plan); engineBase > llmRisk {
			llmRisk = engineBase // 只升不降
		}
		llmAssessment, _ := json.Marshal(ccReport)

		// ③ 审批环节（引擎）：created→running→waiting_approval→终态。迁移失败落终态，不留搁浅环节。
		apStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
			ParentStepID: &planStep.ID, Seq: 4, AgentSlug: "compliance/change-control",
			StepType: "approval", Depth: 1, Status: "created"}
		if err := repo.CreateStep(ctx, s.deps.DB, apStep); err != nil {
			return nil, err
		}
		if _, err := repo.TransitionStep(ctx, s.deps.DB, apStep.ID, "created", "running"); err != nil {
			return nil, fmt.Errorf("审批环节启动失败: %w", err)
		}
		if ok, err := repo.TransitionStep(ctx, s.deps.DB, apStep.ID, "running", "waiting_approval"); err != nil || !ok {
			_, _ = repo.SetStepError(ctx, s.deps.DB, apStep.ID, "进入等待审批态失败")
			return nil, fmt.Errorf("审批环节进入等待态失败（ok=%v err=%v）", ok, err)
		}
		approvalID, err := s.deps.Gate.Submit(ctx, sess, apStep, plan, llmRisk, llmAssessment)
		if err != nil {
			return nil, fmt.Errorf("提交审批失败: %w", err)
		}
		_, _ = repo.UpdateSessionStatus(ctx, s.deps.DB, sess.SessionID, "running", "waiting_approval")
		s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventApprovalRequested, "info",
			map[string]any{"approval_id": approvalID, "risk_level": riskLevel(plan), "request_type": plan.RequestType})

		status, execToken, note, err := s.deps.Gate.AwaitDecision(ctx, approvalID)
		_, _ = repo.UpdateSessionStatus(ctx, s.deps.DB, sess.SessionID, "waiting_approval", "running")
		if err != nil {
			// 决策读取失败：环节落 failed 终态（防搁浅），不发布携带空状态的伪造 decided 事件。
			_, _ = repo.SetStepError(ctx, s.deps.DB, apStep.ID, "等待审批失败: "+err.Error())
			return nil, fmt.Errorf("等待审批失败: %w", err)
		}
		if _, err := repo.TransitionStep(ctx, s.deps.DB, apStep.ID, "waiting_approval", approvalToStep(status)); err != nil {
			s.logf("审批环节终态迁移失败: approval=%s status=%s err=%v", approvalID, status, err)
		}
		s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventApprovalDecided, "info",
			map[string]any{"approval_id": approvalID, "status": status, "by": note})

		switch status {
		case "approved":
			return s.executeAndVerify(ctx, sess, planStep.ID, approvalID, plan, execToken)
		case "rejected":
			reviseNote = note
			continue // 修订后重提
		case "cancelled": // 用户取消：会话已由取消 API 置 cancelled 终态
			return nil, fmt.Errorf("审批单已被用户取消，会话终止")
		default: // expired：超时 deny by default
			s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventApprovalExpired, "warn",
				map[string]any{"approval_id": approvalID, "policy": "超时未批一律不执行"})
			return nil, fmt.Errorf("审批超时未批准，会话按失败收敛（deny by default）")
		}
	}
	return nil, fmt.Errorf("方案经 %d 次提交仍未获批准，会话按失败收敛", maxAttempts)
}

// executeAndVerify 批准后的链式执行+验证：经 change-control 治理边派 heal-execute（dry-run）与 post-verify。
func (s *Scheduler) executeAndVerify(ctx context.Context, sess *model.Session, planStepID uint64,
	approvalID string, plan *protocol.Report, token string) (*protocol.Report, error) {

	// 治理边断言：执行必经变更管控（全拓扑唯一 allow 边；矩阵配错=测试红）。
	if err := s.deps.Guard.Assert("compliance/change-control", "workflow/heal-execute", 2); err != nil {
		return nil, fmt.Errorf("执行派发被拓扑拒绝: %w", err)
	}
	// 一次性核销执行凭据（§5.2）；失败=凭据不可信，拒绝执行并留痕。
	ok, err := s.deps.Gate.ConsumeToken(ctx, approvalID, token)
	if err != nil || !ok {
		s.pub(sess.SessionID, sess.CaseID, &planStepID, eventbus.EventReportViolation, "error",
			map[string]any{"error": "执行凭据核销失败", "approval_id": approvalID})
		return nil, fmt.Errorf("执行凭据核销失败（拒绝执行）: %v", err)
	}

	// 灾难命令黑名单前置（宿主侧；MCP server 端 safety 门为第二层）。
	if dangerous := executors.ScreenSteps(plan.Recommendation.Steps.Std()); len(dangerous) > 0 {
		return nil, fmt.Errorf("方案包含被禁止的命令，拒绝执行: %v", dangerous)
	}

	// 真执行：确定性执行器逐步骤调 shell_execute（不经 LLM——步骤文本已审批固化）。
	execStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStepID, Seq: 4, AgentSlug: "workflow/heal-execute",
		StepType: "execute", Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.deps.DB, execStep); err != nil {
		return nil, err
	}
	_, _ = repo.TransitionStep(ctx, s.deps.DB, execStep.ID, "created", "running")
	pub := func(typ, level string, payload map[string]any) {
		s.pub(sess.SessionID, sess.CaseID, &execStep.ID, typ, level, payload)
	}
	var exec *protocol.Report
	if s.deps.Pool != nil {
		shellTool, terr := s.toolsForServer(ctx, "terminal-assistant", []string{"shell_execute"})
		if terr != nil {
			_, _ = repo.SetStepError(ctx, s.deps.DB, execStep.ID, terr.Error())
			return nil, fmt.Errorf("取执行工具失败: %w", terr)
		}
		inv, iok := shellTool.(tool.InvokableTool)
		if !iok {
			return nil, fmt.Errorf("shell_execute 不是可调用工具")
		}
		inv = runner.WithTimeout(inv) // 真执行与 agent 采集面同防护：远端命令挂起不冻结会话协程
		exec, err = executors.RealRun(ctx, plan, executors.RealRunDeps{
			Host: sess.Host, ShellTool: inv,
			Publish: func(typ, level string, payload map[string]any) { pub(typ, level, payload) },
		})
	} else {
		exec, err = executors.DryRun(ctx, plan, func(typ, level string, payload map[string]any) {
			pub(typ, level, payload)
		})
	}
	if err != nil {
		_, _ = repo.SetStepError(ctx, s.deps.DB, execStep.ID, err.Error())
		return nil, fmt.Errorf("执行失败: %w", err)
	}
	if raw, jerr := json.Marshal(exec); jerr == nil {
		_ = repo.SetStepReport(ctx, s.deps.DB, execStep.ID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.deps.DB, execStep.ID, "running", "succeeded")

	// 验证环节：change-control → post-verify。
	if err := s.deps.Guard.Assert("compliance/change-control", "compliance/post-verify", 2); err != nil {
		return nil, fmt.Errorf("验证派发被拓扑拒绝: %w", err)
	}
	verify := executors.VerifyReport(plan, exec)
	vStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStepID, Seq: 5, AgentSlug: "compliance/post-verify",
		StepType: "verify", Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.deps.DB, vStep); err != nil {
		return nil, err
	}
	if raw, err := json.Marshal(verify); err == nil {
		_ = repo.SetStepReport(ctx, s.deps.DB, vStep.ID, raw)
	}
	// created→succeeded 是转移表非法转移（守卫接线后会 0 行落空，环节永远停在 created）：
	// 走 created→running→succeeded 标准两段。
	if _, err := repo.TransitionStep(ctx, s.deps.DB, vStep.ID, "created", "running"); err != nil {
		return nil, fmt.Errorf("验证环节启动失败: %w", err)
	}
	if _, err := repo.TransitionStep(ctx, s.deps.DB, vStep.ID, "running", "succeeded"); err != nil {
		return nil, fmt.Errorf("验证环节收敛失败: %w", err)
	}
	return verify, nil
}

// recoverGrace 恢复宽限期：批准/驳回/过期的判定时间在该窗口内视为"活流程可能仍在处理"，不介入
// （活流程从决策到状态迁移是毫秒级；多副本下也以此避免与存活副本碰撞）。
const recoverGrace = 30 * time.Second

// RecoverApproved 审批中断恢复（实弹缺口 2026-09-08）：编排进程死亡后，waiting_approval 会话永久搁浅——
// 审批行不会自行推进，dispatcher 只认领 created 会话。按会话扫描收敛：
//   - 最新审批 approved 且 token 未核销（执行未开始）→ 重入执行尾段（executeAndVerify + 收敛）；
//   - 最新审批 expired/cancelled/rejected → deny by default 收敛为 failed（审计补事件）；
//   - pending → 活流程正在等待，跳过；token 已核销（执行中被打断）→ 不自动重跑（可能已有副作用），留人工。
//
// 恢复前有宽限期判定 + 会话状态条件迁移（waiting_approval→running 零行即放弃），多副本安全。
func (s *Scheduler) RecoverApproved(ctx context.Context) error {
	db := s.deps.DB
	sessions, err := repo.ListSessionsByStatus(ctx, db, "waiting_approval", 50)
	if err != nil {
		return err
	}
	now := time.Now()
	for i := range sessions {
		sess := &sessions[i]
		a, err := repo.LatestApprovalForSession(ctx, db, sess.SessionID)
		if err != nil || a == nil {
			continue
		}
		// 锚定时间：有决策时间用决策时间；expired/cancelled 无决策时间以截止时间锚定。
		decided := a.ExpiresAt
		if a.DecidedAt != nil {
			decided = *a.DecidedAt
		}
		if now.Sub(decided) < recoverGrace {
			continue // 宽限期内：活流程可能仍在处理
		}
		switch a.Status {
		case "approved":
			if a.TokenUsedAt != nil {
				continue // 执行中被打断：不自动重跑
			}
			s.resumeApproved(ctx, db, sess, a)
		case "expired", "cancelled", "rejected":
			ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, "waiting_approval", "running")
			if err != nil || !ok { // 他方已处理
				continue
			}
			_, _ = repo.TransitionStep(ctx, db, a.StepID, "waiting_approval", approvalToStep(a.Status))
			s.finishSessionFailed(ctx, sess, fmt.Errorf(
				"会话中断且审批已终态（%s）：按 deny by default 收敛，请重新发起", a.Status))
		default: // pending：活流程等待中
		}
	}
	return nil
}

// recoverStall 事件静默阈值：running 会话超过该时长无任何 bq_event（活跃编排即使在长步骤
// 期间，reasoning/tool_call/执行进度事件也在持续产生），判定编排已死。
const recoverStall = 10 * time.Minute

// RecoverInterrupted running 搁浅回收（缺口补齐：RecoverApproved 只管 waiting_approval——
// 编排进程死于 running 的会话此前重启后无人认领，永久搁浅）。语义取 deny by default：
// 不做步骤级重放（诊断链重跑会产生重复环节与二次审批，执行段可能有副作用），而是收敛为
// failed 并写明恢复路径（用户可注入新输入续跑）。仅回收 owner 为空/本副本的会话，
// 不碰其他存活副本正在编排的会话（跨副本租约级回收见 PHASE3_PLAN 后段）。
func (s *Scheduler) RecoverInterrupted(ctx context.Context) error {
	db := s.deps.DB
	sessions, err := repo.ListRunningSessions(ctx, db, s.instanceID(), 50)
	if err != nil {
		return err
	}
	now := time.Now()
	for i := range sessions {
		sess := &sessions[i]
		last, err := repo.LastEventAt(ctx, db, sess.SessionID)
		if err != nil {
			continue
		}
		if last.IsZero() {
			last = sess.CreatedAt // 无事件（首个事件落库前即中断）：以创建时间锚定
		}
		if now.Sub(last) < recoverStall {
			continue
		}
		ok, err := repo.FinalizeSession(ctx, db, sess.SessionID, "running", "failed",
			fmt.Sprintf("## 会话失败\n\n编排中断（进程重启或副本切换，事件静默超过 %s），按 deny by default 收敛为失败。请重新发起或注入新输入续跑。", recoverStall))
		if err != nil || !ok { // 他方已处理
			continue
		}
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error",
			map[string]any{"error": "编排中断恢复：事件静默超阈，会话按失败收敛（by=recovery）"})
	}
	return nil
}

// resumeApproved 已批准未核销审批单的重入：条件迁移认领 → 审批环节补账 → 执行尾段 → 收敛。
func (s *Scheduler) resumeApproved(ctx context.Context, db *gorm.DB, sess *model.Session, a *model.Approval) {
	ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, "waiting_approval", "running")
	if err != nil || !ok { // 他方已处理（多副本/重入竞争）
		return
	}
	// 审批环节行补账（审计连续）：环节迁移 + 补发 decided 事件。
	_, _ = repo.TransitionStep(ctx, db, a.StepID, "waiting_approval", "approved")
	s.pub(sess.SessionID, sess.CaseID, &a.StepID, eventbus.EventApprovalDecided, "info",
		map[string]any{"approval_id": a.ApprovalID, "status": "approved", "by": "recovery"})

	var plan protocol.Report
	if err := json.Unmarshal(a.PlanReport, &plan); err != nil {
		s.finishSessionFailed(ctx, sess, fmt.Errorf("恢复失败：方案快照解析: %w", err))
		return
	}
	planStepID := uint64(0)
	if apStep, err := repo.GetStep(ctx, db, a.StepID); err == nil && apStep.ParentStepID != nil {
		planStepID = *apStep.ParentStepID // 执行环节挂在 heal-plan 步之下
	}
	status, token, _, err := s.deps.Gate.AwaitDecision(ctx, a.ApprovalID) // approved → 立即返回推导 token
	if err != nil || status != "approved" {
		s.finishSessionFailed(ctx, sess, fmt.Errorf("恢复失败：审批凭据不可用（status=%s err=%v）", status, err))
		return
	}
	final, xerr := s.executeAndVerify(ctx, sess, planStepID, a.ApprovalID, &plan, token)
	if xerr != nil {
		s.finishSessionFailed(ctx, sess, xerr)
		return
	}
	_, _ = repo.FinalizeSession(ctx, db, sess.SessionID, "running", "succeeded", protocol.Render(final))
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info", map[string]any{"status": "succeeded"})
}

// finishSessionFailed 恢复路径的失败收敛（与 HandleTask 错误尾段同语义；报告+状态单事务）。
func (s *Scheduler) finishSessionFailed(ctx context.Context, sess *model.Session, err error) {
	_, _ = repo.FinalizeSession(ctx, s.deps.DB, sess.SessionID, "running", "failed", "## 会话失败\n\n"+err.Error())
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": err.Error()})
}

// toolsForServer 从 MCP 池取指定 server 的工具（真执行用）。
func (s *Scheduler) toolsForServer(ctx context.Context, server string, allow []string) (tool.BaseTool, error) {
	if s.deps.Pool == nil {
		return nil, fmt.Errorf("MCP 池未装配")
	}
	specs := []agentkitmcp.ToolSpec{{Server: server, Allow: allow}}
	tools, err := s.deps.Pool.Tools(ctx, specs)
	if err != nil {
		return nil, err
	}
	if len(tools) == 0 {
		return nil, fmt.Errorf("server %q 未返回工具", server)
	}
	return tools[0], nil
}

// asDeny errors.As 别名（避免测试外重复样板）。
func asDeny(err error, target **dispatch.DenyError) bool { return errors.As(err, target) }

// stubDomain stub agent 的领域名。
func stubDomain(slug string) string {
	switch slug {
	case "specialists/memory-analysis":
		return "内存"
	case "specialists/io-analysis":
		return "IO与存储"
	case "specialists/network-analysis":
		return "网络"
	default:
		return "未知"
	}
}

// patrolFlow 巡检编排（P1 第二入口）：并行多域只读采集 → 异常项聚合。
func (s *Scheduler) patrolFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error) {
	patrolStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: "workflow/system-patrol", StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.deps.DB, patrolStep); err != nil {
		return nil, fmt.Errorf("创建巡检环节失败: %w", err)
	}
	patrolID := patrolStep.ID
	_, _ = repo.TransitionStep(ctx, s.deps.DB, patrolID, "created", "running")
	s.pub(sess.SessionID, sess.CaseID, &patrolID, eventbus.EventStepStarted, "info", map[string]any{"agent": "workflow/system-patrol"})

	type child struct{ slug, instruction string }
	children := []child{
		{"platform/ask-ops", "巡检采集：性能快照、系统清单、日志设施状态。巡检诉求：" + input},
		{"specialists/security-assistant", "安全基线巡检：security-switch/SELinux/审计/认证/SSH 配置"},
		{"specialists/memory-analysis", "内存维度巡检"},
		{"specialists/io-analysis", "IO 与存储维度巡检"},
		{"specialists/network-analysis", "网络维度巡检"},
	}
	results := make([]protocol.Report, len(children))
	var wg sync.WaitGroup
	for i, c := range children {
		wg.Add(1)
		go func(i int, c child) {
			defer wg.Done()
			_, rep, err := s.runAgentStep(ctx, sess, &patrolID, i+1,
				"workflow/system-patrol", c.slug, "readonly", c.instruction, 2, nil)
			if err != nil || rep == nil {
				results[i] = degradedReport(c.slug, fmt.Errorf("子环节失败: %v", err))
				return
			}
			results[i] = *rep
		}(i, c)
	}
	wg.Wait()

	report := Aggregate("workflow/system-patrol", results)
	report.Symptom = "检测对象：" + sess.Host + "。" + input
	report.Domain = "巡检"
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(ctx, s.deps.DB, patrolID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.deps.DB, patrolID, "running", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &patrolID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": report.Confidence, "anomalies": len(report.Evidence)})
	return &report, nil
}
