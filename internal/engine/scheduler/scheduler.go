package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/pii"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 调度器核心：类型装配、事件出口、会话主循环 HandleTask。
// 按职责拆分：dialogue.go 跨轮历史 · usage.go 用量计价 · steps.go 环节执行
// flows.go 编排流 · plan.go 治理闭环 · recovery.go 中断恢复与取消。

// Logger 调度器最小日志面（logx.Logger 的子集；nil = 静默）。
type Scheduler struct {
	deps  atomic.Pointer[Deps] // 平台化热替换：reload/启停后整体原子换新（Swap）
	capMu sync.Mutex           // 能力画像缓存锁（dispatch.go；TTL 30s）
	cap   *capabilityCache

	bootedAt time.Time // 进程启动锚点（RecoverBootOrphans 启动对账的判据零点；New 时定格）

	mu      sync.Mutex
	cancels map[string]context.CancelCauseFunc // 运行中会话的协作式取消句柄（Cancel API 用，带取消原因）

	eventsDropped atomic.Int64 // 事件落库失败累计（审计+SSE 双丢，非零即 DB 面异常；指标面直读）
}

// New 构造。
func New(deps Deps) *Scheduler {
	s := &Scheduler{cancels: map[string]context.CancelCauseFunc{}, bootedAt: time.Now()}
	s.deps.Store(&deps)
	return s
}

// d 当前生效依赖集（读无锁；运行中会话持旧值跑完，新意图用新值）。
// 未装配（tests 直构 &Scheduler{}）时返回空集——各字段零值语义与旧 deps 零值一致。
func (s *Scheduler) d() *Deps {
	if dp := s.deps.Load(); dp != nil {
		return dp
	}
	return &Deps{}
}

// Swap 原子换依赖集（ExpertSvc reload/启停的 rebuild 钩子回调此方法；须传入完整 Deps——
// DB/Bus/Gate/Pool/Search 等不随包变化，调用方从旧值拷贝）。
func (s *Scheduler) Swap(nd Deps) { s.deps.Store(&nd) }

// SetGovernance 运行时治理开关（settings 页热更新，spec 2026-09-20-console-settings-page）：
// 原子换入当前快照的拷贝改两字段——逐 run 读 d()，下一个编排即生效；与 reload-Swap
// 并发为整快照 last-write-wins（与既有 Swap 语义同级）。
func (s *Scheduler) SetGovernance(chainAllowExecute, judgeEnabled bool) {
	nd := *s.d()
	nd.ChainAllowExecute = chainAllowExecute
	nd.JudgeEnabled = judgeEnabled
	s.deps.Store(&nd)
}

// SetIntentModel 热更意图模型名（llm_usage 归因展示/定价键；settings 页模型换装跟随）。
func (s *Scheduler) SetIntentModel(name string) {
	nd := *s.d()
	nd.IntentModel = name
	s.deps.Store(&nd)
}

// SetPricing 热更定价表（settings 页覆盖层；usage 计价逐次读 d()，下一笔 llm_usage 即生效）。
func (s *Scheduler) SetPricing(pricing map[string]ModelPricing) {
	nd := *s.d()
	nd.Pricing = pricing
	s.deps.Store(&nd)
}

// SetTimeouts 热更编排运行时上限（settings 页治理覆盖；SessionTimeout 逐次读 d()、
// StepTimeout 环节启动时读——保存后新会话/新环节即生效，进行中不回溯）。
func (s *Scheduler) SetTimeouts(session, step time.Duration) {
	nd := *s.d()
	nd.SessionTimeout = session
	nd.StepTimeout = step
	s.deps.Store(&nd)
}

// Deps 当前依赖集快照拷贝（rebuild 派生新 Deps 的基准）。
func (s *Scheduler) Deps() Deps { return *s.d() }

func (s *Scheduler) logf(format string, args ...any) {
	if s.d().Log != nil {
		s.d().Log.Errorf(format, args...)
	}
}

// logWarn 告警档日志（logf 恒为 error 档；降级/回落这类「已自愈但需留痕」的场景走这里）。
func (s *Scheduler) logWarn(format string, args ...any) {
	if s.d().Log != nil {
		s.d().Log.Warnf(format, args...)
	}
}

func (s *Scheduler) instanceID() string { return s.d().InstanceID }

// trackCancel 注册协作式取消句柄并返回注销 cleanup（defer trackCancel(id, cancel)()）。
// HandleTask 与 resumeApproved 双消费点共用——注册/注销必须成对且仅在认领成功后注册
// （败者的无条件 delete 曾把胜者句柄删掉，会话对 Cancel API 不可见）。
func (s *Scheduler) trackCancel(sessionID string, cancel context.CancelCauseFunc) func() {
	s.mu.Lock()
	s.cancels[sessionID] = cancel
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.cancels, sessionID)
		s.mu.Unlock()
	}
}

// execTimeout 调度器真执行路径（shell_execute 执行 / 性能快照采集）的单次工具调用超时——
// 与 agent 采集面（toolsFor 内 WithTimeoutFor(r.toolTimeout)）共用同一 mcp.tool_timeout 配置。
// 未配置=0，由 WithTimeoutFor 回落缺省 120s；tests 直构 &Scheduler{} 时 Runner 为 nil，防解引用。
func (s *Scheduler) execTimeout() time.Duration {
	if r := s.d().Runner; r != nil {
		return r.ToolTimeout()
	}
	return 0
}

// detachedCtx 与编排生命周期无关的短超时写入上下文（取消/停机收敛路径的终态落库专用）。
func detachedCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// pub 引擎事件唯一出口：先同步落库 bq_event（拿自增 ID 作 SSE after 游标的唯一单调空间，
// 跨重启/跨副本成立），再广播到进程内总线（后台消费方）与会话 Hub（SSE 按会话秒达）。
// 落库失败=审计事件丢失：计数+告警并放弃广播——宁可 SSE 少一帧，不可游标出现伪造 ID。
func (s *Scheduler) pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	// 载荷脱敏（落库与 SSE 同一出口）：工具参数/返回文本可能携带凭据。
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	// PII 价值面（批次二百七十八）：手机号/身份证按价值模式打码——bq_event 永久
	// 留存+SSE 回放，值本身即敏感与键名无关（logredact 键名/凭据形态之外的面）。
	payload, _ = pii.RedactValue(payload).(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{
		SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: repo.MustPayload(payload), CreatedAt: time.Now(),
	}
	if err := repo.InsertEvent(ctx, s.d().DB, &row); err != nil {
		n := s.eventsDropped.Add(1)
		s.logf("事件落库失败（已丢弃，不进 SSE/审计；累计 %d）: type=%s session=%s err=%v", n, typ, sessionID, err)
		return
	}
	ev := eventbus.Event{
		ID: row.ID, SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
	}
	s.d().Bus.Broadcast(ev)
	// Hub 直投：本副本 SSE 连接零延迟收到（跨副本/丢帧由 event-tail ≤1s 从 bq_event
	// 补灌 Hub，重复帧被 SSE 游标幂等吸收）。
	if h := s.d().Hub; h != nil {
		h.Publish(ev)
	}
}

// EventsDropped 事件落库失败累计（指标面直读）。
func (s *Scheduler) EventsDropped() int64 { return s.eventsDropped.Load() }

// pubStepFinished 环节收口事件（step_finished）：前端据此即时刷新环节状态/耗时——
// 此前环节完成只落库不发事件，控制台状态标签要等会话结束的详情重拉才收敛（存量缺口）。
func (s *Scheduler) pubStepFinished(sid, cid string, stepID uint64, agent, status string) {
	s.pub(sid, cid, &stepID, eventbus.EventStepFinished, "info", map[string]any{"agent": agent, "status": status})
}

// policyGate 操作审计门缺省兜底（tests 直构 &Scheduler{} 时 Deps 未装配）：
// 内置基座 = confirm 语义，全部行为与存量一致。
func (s *Scheduler) policyGate() *policy.Gate {
	if g := s.d().PolicyGate; g != nil {
		return g
	}
	return policy.NewGate(nil, nil)
}

// PublishOperationAudited 工具面审计事件出口（runner auditEmitter 回调）：
// 与 pub 同一落库+SSE 语义，operation_audited 事件含裁决者/依据（spec §5 插点二）。
func (s *Scheduler) PublishOperationAudited(sessionID, caseID string, stepID uint64, toolName string, dec policy.Decision, mode policy.Mode) {
	s.pub(sessionID, caseID, &stepID, eventbus.EventOperationAudited, "info", map[string]any{
		"op_type": "tool_call", "tool": toolName, "mode": string(mode),
		"verdict": string(dec.Verdict), "decider": string(dec.Decider),
		"rule_id": dec.RuleID, "reason": dec.Reason,
	})
}

// Publish 旁路面事件出口（watchdog 配对泄漏告警等）：复用 pub 的脱敏落库+SSE 广播路径，
// 避免旁路组件各自拼 InsertEvent+Broadcast（脱敏语义分叉）。
func (s *Scheduler) Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	s.pub(sessionID, caseID, stepID, typ, level, payload)
}

// ErrUserCancelled 用户经取消 API 触发的取消原因（WithCancelCause 区分于进程停机的 ctx 取消——
// 停机不落终态，running/waiting_approval 留给恢复循环按搁浅语义收敛）。
var ErrUserCancelled = errors.New("会话被用户取消")

// ErrSteered 用户运行中注入 takeover（接管）：与 ErrUserCancelled 同走 ctx 协作中止，
// 但收尾语义不同——不落 cancelled 终态，而是写环节摘要后回 created 立即续跑
// （spec 2026-09-13-interrupt-insert §4；收尾分流见 HandleTask 尾段两个取消检查点）。
var ErrSteered = errors.New("会话被用户新输入接管")

// ErrSessionDeadline 会话级墙钟超时（scheduler.session_timeout，0=关闭）的原因值：
// WithTimeoutCause 携带，收尾段与 ErrUserCancelled/进程停机三分——超时落 timed_out 终态
// （FR-12 对自动化可见；notifier/automation_svc 既有 timed_out 分支直接复用），
// 进程停机仍不落终态留给恢复循环。等待审批同样计入：生产配置须 ≥ 审批 TTL。
var ErrSessionDeadline = errors.New("会话超过会话级时限")

// HandleTask 会话主循环：意图 → 路由 → 环节编排 → 审批等待 → 汇总渲染。
// 本轮输入取自 bq_session_input 队列（admitted 按准入序拼接，输入单源——pending_input
// 列已退役）。返回会话终态（succeeded|failed；"" = 未接手——会话已被他路认领或已取消）。
// panic 就地转失败收敛（进程存活）：编排代码 panic 此前会杀死整个服务，
// 正是"running 会话搁浅"的产生源之一。
func (s *Scheduler) HandleTask(ctx context.Context, sess *model.Session) (finalStatus string, err error) {
	defer s.recoverPanic(ctx, sess)

	// 协作式取消：注册句柄（带取消原因）。用户取消与进程停机都表现为 ctx 中止，
	// 靠 Cause 区分收敛语义（见错误尾段）。基座先做轮次排水脱钩（批次二百九十四）：
	// 根 ctx 取消（SIGTERM→bootstrap 关停）不再即时杀轮，由 DrainTurns closer 统一
	// 等待/收刀——计划内重启零孤儿零体验损失；conf 负值=存量语义（脱钩旁路）。
	ctx, cancel := context.WithCancelCause(s.detachTurnCtx(ctx))
	defer cancel(nil)

	// 会话级墙钟上限（0=关闭）：WithTimeoutCause 携带专属原因值，收尾段与用户取消/
	// 进程停机三分——超时落 timed_out 终态（deny-by-default 家族：超时的产出不可信），
	// 停机仍不落终态留给恢复循环。父 ctx 取消时子 ctx 的 Cause 传播父原因，协作取消
	// 语义不受影响。shared 模式（P1-4）：自动续跑轮沿用首轮写入的 deadline_at 锚点，
	// 锚点已过期则标记 sharedExpired，认领迁移后立即 timed_out 收敛。
	sharedExpired := false
	if st := s.d().SessionTimeout; st > 0 {
		if s.d().SharedWallClock && sess.DeadlineAt != nil {
			if remain := time.Until(*sess.DeadlineAt); remain <= 0 {
				sharedExpired = true
			} else {
				var dcancel context.CancelFunc
				ctx, dcancel = context.WithTimeoutCause(ctx, remain, ErrSessionDeadline)
				defer dcancel()
			}
		} else {
			var dcancel context.CancelFunc
			ctx, dcancel = context.WithTimeoutCause(ctx, st, ErrSessionDeadline)
			defer dcancel()
		}
	}

	db := s.d().DB

	// 认领迁移：零行 = 已被他路接手（dispatcher 与创建方双跑守卫——迁移结果此前被丢弃，
	// 同一会话可能并发产出两套环节/审批单）或已被取消。未接手者不产出任何环节与事件。
	started, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionCreated, model.SessionRunning)
	if err != nil {
		return model.SessionFailed, err
	}
	if !started {
		return "", nil
	}
	// 取消句柄在认领成功后才注册：此前注册在认领前——并发重入时败者（认领零行退出）
	// 的无条件 delete 会把胜者的句柄删掉，运行中会话从此对 Cancel API 不可见。
	defer s.trackCancel(sess.SessionID, cancel)()

	// 轮次生命周期括号（批次二百八十四）：认领成功即落 turn_started，收尾出口落
	// turn_ended（payload.status=本函数返回的会话终态）。停机路径不落 turn_ended——
	// 轮括号保持开放，由恢复循环/启动对账以 closed_by=recovery|boot-reconcile 关闭；
	// panic 路径由 recoverPanic 以 closed_by=panic 关闭（本 defer 在 ("", nil) 返回时
	// 静默，避免与 recoverPanic 双写）。pub 内部自持独立 ctx，编排 ctx 已取消也能落库。
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventTurnStarted, "info",
		map[string]any{"entry": sess.Entry})

	// 选模悬空检查（批次二百五十二）：会话档案不在已装配链快照=本轮回落缺省链并显形
	// 事件，不静默换脑（配置变了运行面必须留痕）。位置在轮括号开启之后（批次二百九十六）：
	// 此前在认领前——checkModelProfileFallback panic 时 recoverPanic 会关一个从未开过的
	// 括号（孤儿 turn_ended）；probe 是用户代码面（ModelProbe 闭包），挪进括号内语义更严
	// （panic 收口=带 opener 的正常闭合）。
	s.checkModelProfileFallback(sess)
	defer func() {
		if finalStatus == "" && err == nil {
			return // panic（recoverPanic 收口）或接管迁移零行竞态：括号由对应路径关闭
		}
		if finalStatus == "" && err != nil && ctx.Err() != nil {
			return // 进程停机（收尾漏斗唯一 ("", ctx.Err()) 出口）：不落 turn_ended，括号留给恢复循环/启动对账（不谎报正常收尾）
		}
		payload := map[string]any{"status": finalStatus, "closed_by": "loop"}
		if err != nil {
			payload["error"] = err.Error()
		}
		if finalStatus == "" {
			payload["status"] = model.SessionFailed // 异常出口（err 非空但无终态名）：按失败定性
		}
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventTurnEnded, "info", payload)
	}()

	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionCreated, "info",
		map[string]any{"entry": sess.Entry, "host": sess.Host, "cluster": sess.Cluster, "case_id": sess.CaseID})

	// shared 墙钟锚点：首轮认领成功后写入（自动续跑轮由此沿用同一 deadline）；锚点已
	// 过期的续跑轮（认领排队窗口消耗完余量）立即 timed_out 收敛，不再进编排。
	if s.d().SessionTimeout > 0 && s.d().SharedWallClock {
		if sess.DeadlineAt == nil {
			ddl := time.Now().Add(s.d().SessionTimeout)
			_ = repo.SetSessionDeadline(ctx, db, sess.SessionID, &ddl)
		} else if sharedExpired {
			dctx, dcancel := detachedCtx()
			defer dcancel()
			s.foldHistoryOnOverwrite(db, sess) // 超时报告覆写 FinalReport 前折叠旧结论（续跑轮过期分支）
			return s.finalizeTimedOut(dctx, db, sess, nil)
		}
	}

	// 真队列消费（输入单源）：本轮输入 = 队列全部 admitted 条目按准入序拼接（接管条目是
	// 唯一 admitted 行时自然成为本轮主语）。条目逐条标 consumed，消费与入队两侧竞态由
	// 事务快照隔离——消费窗口内新插入的条目留给下一轮，不丢不重。
	// 空轮 = 输入单源不变式破坏（认领条件含 EXISTS admitted；接管竞态由收尾段
	// queue-aware 判定兜住）——响亮收敛 failed，不静默空转烧路由/LLM。
	input, qerr := repo.ConsumeSessionInputs(ctx, db, sess.SessionID)
	if qerr != nil {
		return s.finalizeTaskError(ctx, db, sess, fmt.Errorf("队列消费失败: %w", qerr))
	}
	if strings.TrimSpace(input) == "" {
		return s.finalizeTaskError(ctx, db, sess, errors.New("空轮：认领会话无 admitted 输入（输入单源不变式破坏，请排查认领/收尾竞态）"))
	}

	// 会话附件注入（批次八十三）：文本类附件内容拼 flowInput（LLM 面）；input 原样进
	// 路由——词表/硬规则/消歧只认用户原文，附件文本不参与路由判定（与跨轮历史同纪律，
	// 防日志里的「执行/检查」字样污染意图面）。附件面未装配或消费失败只降级不阻断编排。
	attBlock := ""
	if s.d().Attachments != nil {
		if block, aerr := s.d().Attachments.ConsumeForRound(ctx, sess.SessionID); aerr != nil {
			s.logf("session=%s 附件消费失败（跳过注入）: %v", sess.SessionID, aerr)
		} else {
			attBlock = strings.TrimSpace(block)
		}
	}

	// 跨轮对话历史（多轮续跑的记忆面）：喂给 LLM 面（路由语义选路 + 专家 prompt）；
	// 确定性词表匹配仍用原始输入，防历史文本污染硬规则/消歧。
	history := s.dialogueHistory(ctx, sess, input)
	flowInput := input
	if attBlock != "" {
		flowInput += "\n\n" + attBlock
	}
	if history != "" {
		flowInput = history + "\n\n【本轮用户输入】\n" + flowInput
	}

	// 会话对话模式（批次四十）：quick/deep 轮向 LLM 面声明当前模式（对标 ZCode
	// runtime_mode 通道；SystemReminder 单源防伪）。
	if mode := sessionConvMode(sess); mode != ConvModeAuto {
		if remind := conversationModeReminder(mode); remind != "" {
			flowInput = remind + "\n\n" + flowInput
		}
	}

	// 会话级用量归因：意图路由等环节外 LLM 调用也计入会话（无 StepID，事件不挂环节，
	// agent 标 intent 供账本按环节分解时不落 unknown 桶）；环节内调用在 runner.Run 里覆写。
	ctx = llm.WithAttribution(ctx, llm.Attribution{
		SessionID: sess.SessionID, CaseID: sess.CaseID, Agent: "intent", Model: s.d().IntentModel,
	})

	// 路由决策与留痕（routeInput）：healthcheck 确定性入口 / 澄清与 term 衔接状态机 /
	// 意图分类 → dec；随路写澄清挂起态、反问改写、粘性锚点回写、路由事件与标准化注入。
	// quick/deep 模式轮跳过分诊（模式本身就是用户给的分诊答案，直接构造确定性 dec）。
	// 通用轨交接分诊（批次二百零七）更前置一档——确认构式含处置词族，不抢在硬规则前
	// 就会被劫去直派执行面（判定次序即正确性）。
	// 平台元问题短路（批次二百三十五）再前置 modeDecision 一档：explore/quick/deep 的
	// 模式短路对输入零判定，「你是谁」进不了 classifyAll 就被派去巡检（实弹
	// sess-1008-3gfvw7ed）——本面不接管则零值回落，模式/路由语义零漂移。命中时路由
	// 事件自发（routeInput 不经过，控制台决策树该轮不能空白）。
	// 寒暄客套短路（批次二百六十一）同槽再一面：问候/感谢/道别不进编排也不落 P5 兜底
	// 引导话术（实弹 sess-1010-akyekwwv：一句「你好啊」收配置键行话机械报告）。
	var dec Decision
	if handoffDec := s.adviceHandoffDecision(ctx, sess, input); handoffDec.Target != "" {
		dec = handoffDec
	} else if metaDec := s.metaQuestionDecision(input); metaDec.Target != "" {
		dec = metaDec
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventIntentRouted, "info", map[string]any{
			"priority": dec.Priority, "target": dec.Target, "reason": dec.Reason, "source": dec.Source,
			"track": DecisionTrack(dec.Target), "meta": dec.Meta, "trace": dec.Trace,
		})
	} else if chitDec := s.chitchatDecision(input); chitDec.Target != "" {
		dec = chitDec
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventIntentRouted, "info", map[string]any{
			"priority": dec.Priority, "target": dec.Target, "reason": dec.Reason, "source": dec.Source,
			"track": DecisionTrack(dec.Target), "chitchat": dec.Chitchat, "trace": dec.Trace,
		})
	} else if modeDec := s.modeDecision(sess); modeDec.Target != "" {
		dec = modeDec
	} else {
		// GenAI span 包裹（批次一百一十八 G 项）：gen_ai.* 模型归属 + bq.intent.* 决策落点。
		rctx, rsp := intentSpan(ctx, sess.SessionID, sess.CaseID, s.d().IntentModel)
		flowInput, dec = s.routeInput(rctx, db, sess, input, history, flowInput)
		intentSpanEnd(rsp, dec)
	}
	final, err := s.dispatchFlow(ctx, db, sess, input, flowInput, dec)
	if err != nil {
		return s.finalizeTaskError(ctx, db, sess, err)
	}
	return s.finalizeTaskSuccess(ctx, db, sess, final)
}

// dispatchFlow 路由分派（HandleTask 分段提取，批次二十九）：dec 决定编排流——clarify
// 反问、粘性链缺失引导、健康检查、故障链、巡检、包声明链（插拔闸门）、P5 概念类
// （websearch 或引导降级）、其余已注册目标单 agent 直派（allow 边已在路由表启动校验期保证）。
func (s *Scheduler) dispatchFlow(ctx context.Context, db *gorm.DB, sess *model.Session, input, flowInput string, dec Decision) (*protocol.Report, error) {
	// 单环节上限按派发目标动态解析（批次一百八十）：内置重链缺省 → conf 覆盖 →
	// deep 档 ×2，经 ctx 线程到全部环节调用（runAgentStep/收敛文案同源读取）。
	ctx = withStepTimeout(ctx, resolveStepTimeout(s.d(), sess, dec.Target))
	switch {
	case dec.Action == "clarify": // 消歧失败：反问用户，不做臆测派发；关键词挂起到会话供下一轮确定性衔接
		metrics.ObserveIntentClarify("asked")
		// 反问轮显式观测事件（P3-5）：此前反问只有 intent_routed 的 question 字段可辨，
		// 无独立事件——补一条留痕（keyword/question 随 payload，审计与指标直读）。
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventClarifyAsked, "info", map[string]any{
			"keyword": dec.Clarify, "question": dec.Question, "target": dec.Target,
		})
		if dec.Clarify != "" {
			if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, pendingColumnValue(dec.Clarify)); err != nil {
				s.logf("session=%s 记录澄清挂起态失败: %v", sess.SessionID, err)
			}
		}
		// 目标确认反问（target.go）的检测对象尚未成立——如实报「待确认」，不冒认 localhost。
		symptom, summary := symptomLine(sess.Host, input), "意图消歧：需澄清后继续"
		if ParsePendingState(dec.Clarify).Kind == pendingTarget {
			symptom, summary = "检测对象：待确认。"+input, "目标确认：需澄清后继续"
		}
		rep := guidanceReport(symptom, dec.Question, summary)
		rep.AwaitingUser = true // 待确认态专属呈现（批次三百三十四）：反问不是结论，渲染改「待确认」标签
		return rep, nil
	case dec.Action == "chain_disabled":
		// 绑定链不存在/已停用（粘性直派前置裁决）：引导话术，不报错不裸派——
		// 与 Chains 分支的「链已停用」同一话术形态。
		return guidanceReport(symptomLine(sess.Host, input),
			"您要触发的诊断链「"+sess.PinnedExpert+"」不存在或已被停用，请换一种问法或联系管理员启用。",
			"诊断链不可用"), nil
	case dec.Target == TargetHealthcheck:
		return s.healthcheckFlow(ctx, sess, flowInput)
	case dec.Target == TargetFault:
		return s.faultChain(ctx, sess, flowInput, dec.WantPlan)
	case dec.Target == TargetPatrol:
		return s.patrolFlow(ctx, sess, flowInput)
	case s.d().Chains != nil && s.d().Chains[dec.Target] != nil:
		// 包声明诊断链（平台化编排链数据化 v1）：链被禁（会话运行中被禁用场景）→
		// 引导话术+插拔留痕，不跑半截链。
		if !s.d().Plug.Enabled(dec.Target) {
			dec.Trace = append(dec.Trace, TraceNode{Layer: "plug", Label: "插拔闸门（链入口）",
				Detail: dec.Target + " 已停用，转引导话术"})
			return guidanceReport(symptomLine(sess.Host, input),
				"您要触发的诊断链「"+dec.Target+"」已被停用，请换一种问法或联系管理员启用。",
				"诊断链已停用"), nil
		}
		return s.runPackChain(ctx, sess, flowInput, input, s.d().Chains[dec.Target], dec.WantPlan)
	case dec.Target == TargetGeneralist:
		// 通用评估流（批次一百八十三 双轨·通用轨）：三棱镜只读勘探+综合，评估报告收口。
		// 专用分支不走 default 的直派/审批面——顾问无执行语义，绝不提请审批。
		return s.generalistFlow(ctx, sess, input, flowInput)
	case dec.Target == TargetSelf: // P5 概念类：配了检索走 websearch 调研；未配置保持引导话术降级（零环节零 LLM 调用）
		if dec.Chitchat != nil {
			// 寒暄客套直答（批次二百六十一）：同元问题零环节收口——答案卡即终报，
			// 不落 websearch（拿「你好」去公开资料调研是错域）。
			return guidanceReport("检测对象：无（寒暄客套，不涉及主机）",
				dec.Chitchat.Answer, "P5 自答：寒暄客套直答"), nil
		}
		if dec.Meta != nil {
			// 平台元问题直答（批次二百三十五）：身份/模型/配置类问句零环节收口——
			// 不落 websearch（拿「你是谁」去公开资料调研是错域），答案卡即终报。
			return guidanceReport("检测对象：无（平台自身元问题，不涉及主机）",
				dec.Meta.Answer, "P5 自答：平台元问题直答"), nil
		}
		if dec.Guide != nil {
			// 接入引导卡（批次一百八十六）：卡面已给候选深链与话术，正文收口一句话——
			// 不另起 websearch 调研（配置动作的答案在凭证页，不在公开资料里）。
			return guidanceReport("接入对象："+strings.Join(guideTitles(dec.Guide), "、"),
				dec.Guide.Hint+"（对话里只指路；token 等密钥请在凭证页表单里粘贴，不要发进对话）",
				"P5 自答：凭证配置接入引导卡"), nil
		}
		if s.d().Search != nil {
			rep, err := s.simpleAgentFlow(ctx, sess, TargetWebSearch, flowInput)
			if err != nil {
				return nil, err
			}
			// P5 调研也是回答不是诊断（批次二百一十七追加一）：websearch 产物落 answer
			// 档。设档在调用位不在流内——simpleAgentFlow 是通用直派流（:427 服务运维
			// 专家直派），ask-ops 等带真实采集的报告保持诊断大纲。
			if rep != nil {
				rep.Profile = protocol.ProfileAnswer
			}
			return rep, nil
		}
		// 兜底话术用户视角（批次二百六十一）：配置键/SearXNG 等管理员行话不进用户面
		//（接入面在设置页治理段），只给能力引导与示例问句。
		return guidanceReport("检测对象：无（概念类问题，不涉及主机）",
			"概念/操作方法类问题。我能帮你做主机故障排查、巡检、安全审计与运维问答，请描述具体问题（如「检查本机内存」「检查 SSH 暴力破解风险」）；管理员接入公开资料检索后，我还可以帮你调研公开资料。",
			"P5 自答：未接入检索，引导话术"), nil
	default:
		// 路由数据驱动：其余已注册目标一律单 agent 直派。
		final, err := s.simpleAgentFlow(ctx, sess, dec.Target, flowInput)
		if err != nil {
			return nil, err
		}
		// 数据消费型专家直派是回答不是诊断（批次二百三十二，二百一十七追加一 websearch
		// 设档同纪律）：route_group=tooling 专家（禅道/GitLab-CI/报告组装/脚本/终端助手
		// ——工作对象是外部系统数据面，不是主机/集群故障）终报落 answer 直答档，不再硬
		// 撑「影响范围/风险与回退」诊断腔（215 实弹 sess-1008-35amhsvk：查数请求的收口
		// 是一份取数缺口诊断报告）。设档在调用位不在流内——simpleAgentFlow 同时服务
		// ask-ops/security 等真实采集专家，那些保持诊断大纲零漂移。
		if final != nil && s.toolingDispatch(dec.Target) {
			final.Profile = protocol.ProfileAnswer
		}
		// 直派审批提请（批次一百七十七/一百七十八）：approval_subject 专家的
		// requires_approval 方案提请真实审批——此前报告写「待审批确认后执行」但
		// 审批单不存在（一百五十一挂账 (a) 案）。
		return s.maybeSubmitDirectPlan(ctx, sess, dec.Target, final)
	}
}

// routeGroupTooling 工具域组名（_shared/agents.yaml route_groups 词表成员）。
const routeGroupTooling = "tooling"

// toolingDispatch 直派落点是否为数据消费型工具域专家（批次二百三十二）：工作对象是
// 外部系统数据面（禅道/GitLab-CI/报告组装/脚本/终端助手）而非主机/集群故障的专家，
// 终报形态按回答渲染（answer 档）。链目标不入路由表 BySlug 即 false；Reg 缺席
// （降级装配/单测）= false 保持诊断档零漂移。
func (s *Scheduler) toolingDispatch(slug string) bool {
	if slug == "" || s.d().Reg == nil {
		return false
	}
	e, ok := s.d().Reg.Routing().BySlug(slug)
	return ok && e.RouteGroup == routeGroupTooling
}

// isChainAnchor 锚点是否为诊断链：以引擎链视图成员（含包声明链）为准，custom 前缀
// 兜底「已停用/未装载」链的判定（收口为引导话术而非裸路由）。classifyFor 直派分支、
// classifyPinnedLayer 出域判定、updatePinned 锚点保持三处必须同语义（intent.go 注释
// 在案：曾只改一处被另一层抓回）。2026-10-01 215 实弹：包链（workflow/k8s-cluster-audit）
// 曾因只认 custom 前缀不进直派分支——链页「运行」按钮触发的会话被关键词劫去 patrol
// 且锚点被覆写、会话永久脱链。
func (s *Scheduler) isChainAnchor(slug string) bool {
	return (s.d().Chains != nil && s.d().Chains[slug] != nil) || agents.ValidCustomChainSlug(slug)
}

// IsChainInView 链视图成员判定（IntentRouter 出域层探针；仅成员不含前缀兜底——停用
// 链到不了该层）。
func (s *Scheduler) IsChainInView(slug string) bool {
	return s.d().Chains != nil && s.d().Chains[slug] != nil
}

// classifyFor 会话感知分类：绑定专家的会话走粘性路径（硬规则→P0→粘性判定→出域全量链，
// spec 2026-09-13-expert-pinned-session §2），其余（含锚点为空白格）走全量决策链。
// clarify 挂起的确定性衔接在 HandleTask 中先于本方法处理——其直派优先于粘性。
func (s *Scheduler) classifyFor(ctx context.Context, sess *model.Session, input string, history string) Decision {
	// 修复意图接力（批次一百五十）：诊断会话（粘性/集群/链锚点）续轮命中修复词族且
	// 上轮已出诊断结论时，改派 heal-plan 修复方案面（approval_subject，方案仍走审批闸）
	// ——粘性诊断专家 readonly 不出执行面，修复诉求此前只能拿到「建议文本」（215 实弹：
	// 106 会话「帮我修复一些」得到第二份诊断报告）。首轮不触发（诊断诉求的「修复」词
	// 不抢）；上轮无结论不触发（无据可修）。
	// 链出域口径成文（批次一百六十一追加四）：修复词=链出域第三形态（概念题/显式路由
	// 词之外的显式动作）——heal-plan route_keywords 为空表（修复词不入路由词表），链
	// 会话修复诉求若按既有出域口径只会滞留链重跑、再诊断一遍；接力改派优先于链重跑，
	// 锚点不覆写（updatePinned 链锚早退），trace 留痕与另两种逃逸同台可审。
	if history != "" && strings.TrimSpace(sess.FinalReport) != "" && hasRepairCue(strings.ToLower(input)) {
		return Decision{Target: "workflow/heal-plan", WantPlan: true,
			Reason: "修复意图接力：上轮诊断已出结论，改派修复方案面（方案仍走审批）", Source: "repair_handoff",
			Trace: []TraceNode{{Layer: "dispatch", Label: "修复意图接力 → workflow/heal-plan",
				Hit: true, Winner: true, Target: "workflow/heal-plan",
				Detail: "上轮结论在案，修复词接力改派；链锚点会话=出域第三形态，锚点不覆写"}},
		}
	}
	if pinned := strings.TrimSpace(sess.PinnedExpert); pinned != "" {
		// 诊断链直派（spec 2026-09-18-chain-v2-workflow §4/§8；2026-10-01 扩到包链）：
		// 链不在路由表（可派发不可路由），ClassifyPinned 必然降级全量链——这里直接构造
		// pinned 决策。链被停用（不在 Chains 视图）→ 引导话术收口，不报错不裸派。
		if s.isChainAnchor(pinned) {
			if s.d().Chains != nil && s.d().Chains[pinned] != nil {
				// 出域改派（2026-09-28 拍板方案 B）：概念题与显式路由词逃逸链直派——落
				// 全量决策链（概念题守卫自答/专家路由命中），不再重跑整链烧 LLM；其余
				// 追问保持链语义（重跑整链）。锚点不覆写：逃逸轮不改变会话绑定，下一轮
				// 链相关追问仍回链（ClassifyPinned 对非名册 slug 必然降级全量链）。
				lower := strings.ToLower(strings.TrimSpace(input))
				// 路由词逃逸仅追问轮（history!=""）：首轮是运行按钮/告警链路由的显式分发，
				// 输入是链自己的载荷而非追问——「快速体检」含巡检专家 P1 词「体检」时若照
				// 逃逸，显式链运行被整单劫去别的对象（2026-10-01 215 实弹：快查链首轮被
				// 劫去全域巡检，2.14M tok 烧错对象，entry=chain+pinned=专家的僵尸态打穿
				// 链拓扑寻址，e2e P7 包链直派回归段即此形态）。概念题逃逸不分轮次：自答
				// 无派发副作用，两轮次都省整链 LLM。
				routeWord := history != "" && s.d().Intent != nil && s.d().Intent.HasExplicitRouteWord(lower)
				if !chainPinnedEscape(lower, routeWord) {
					return Decision{Target: pinned, Reason: "会话绑定诊断链直派（零选路调用）", Source: "pinned"}
				}
			} else {
				return Decision{Action: "chain_disabled", Reason: "绑定诊断链不存在或已停用", Source: "pinned"}
			}
		}
		// K8s 集群目标会话（2026-09-21）：所有采集/日志/状态诉求都应落在集群面
		//（k8sgpt 工具覆盖 logs/events/resources/analyze）——出域改派会让诉求空转到
		// 本地日志域，粘住不放。
		if sess.Cluster != "" {
			return Decision{Target: pinned, Reason: "K8s 集群目标会话粘性直派", Source: "pinned"}
		}
		// 机器绑定会话首轮忠于绑定（A5 enrich 实弹修正）：alerts/automation 按规则指定
		// 执行者的会话，首轮直接粘性直派，不经出域关键词判定——告警文本天然含「告警/
		// CPU/内存」等 P1 强词，出域判定会把 enrich 会话整体打到诊断链（实证：探针
		// ClassifyPinned 对【外部告警】前缀必出域）。用户粘性会话不受影响，次轮起
		// 出域特性照常（话题漂移仍可换专家）。Source=pinned 与粘性直派同一台账形态
		//（A37 断言 intent_routed.source）。
		if history == "" && model.IsMachineCreator(sess.Creator) {
			return Decision{Target: pinned, Reason: "机器绑定会话首轮粘性直派（enrich/enforce）", Source: "pinned"}
		}
		return s.d().Intent.ClassifyPinned(ctx, input, pinned, history)
	}
	return s.d().Intent.Classify(ctx, input, history)
}

// updatePinned 粘性锚点回写裁决：真专家 slug（非 self/websearch）→ 绑定；其余清空；
// clarify 反问轮不动（反问本身不改话题归属，下一轮消解落点经本方法自然回绑——含
// 消解目标被停用转引导话术时落 self 清空锚点，语义正确）；与现值相同不写库。
// 失败仅告警——锚点是优化不丢功能，下轮大不了重路由。
func (s *Scheduler) updatePinned(ctx context.Context, db *gorm.DB, sess *model.Session, dec Decision) {
	// K8s 集群目标会话：锚点恒为绑定专家（k8s-health），路由结果不覆写——否则「捞 pod
	// 日志」类诉求出域后锚点漂到本地日志域，后续轮次全部在服务本机空转（2026-09-21
	// k8s 106 用户实测）。
	if sess.Cluster != "" {
		return
	}
	// 链会话锚点恒保持（2026-09-28 方案 B 收口；2026-10-01 扩到包链）：绑定对象是
	// 诊断链时，出域逃逸轮（概念题自答/路由词派专家）不覆写绑定——链是会话的持久
	// 身份，逃逸只是单轮绕行，下一轮链相关追问仍回链（此前概念题自答 Target=self
	// 清锚，会话永久脱离链）。
	if s.isChainAnchor(strings.TrimSpace(sess.PinnedExpert)) {
		return
	}
	if dec.Action == "clarify" {
		return
	}
	target := ""
	if dec.Target != TargetSelf && dec.Target != TargetWebSearch {
		target = dec.Target
	}
	if target == strings.TrimSpace(sess.PinnedExpert) {
		return
	}
	if err := repo.SetSessionPinned(ctx, db, sess.SessionID, target); err != nil {
		s.logf("session=%s 粘性锚点回写失败: %v", sess.SessionID, err)
	}
}
