package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/statemachine"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/search"
)

// 调度器核心：类型装配、事件出口、会话主循环 HandleTask。
// 按职责拆分：dialogue.go 跨轮历史 · usage.go 用量计价 · steps.go 环节执行
// flows.go 编排流 · plan.go 治理闭环 · recovery.go 中断恢复与取消。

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

// ModelPricing 单模型定价（USD / 1M tokens；来自 conf llm.pricing，键=模型名精确匹配）。
type ModelPricing struct {
	InputPerM  float64
	OutputPerM float64
}

// Deps 调度器依赖。
type Deps struct {
	DB          *gorm.DB
	Reg         *agents.Registry
	Guard       *dispatch.Guard
	Runner      *runner.Runner
	Bus         *eventbus.Bus
	Intent      *IntentRouter
	Gate        ApprovalGate
	Pool        *agentkitmcp.Pool           // 真执行用（RealRun 取 shell_execute）；nil 时回退 dry-run
	Search      search.Service              // P5 概念类兜底检索（SearXNG）；nil 时概念类走引导话术降级
	Log         Logger                      // 可选；事件落库失败/panic 等引擎侧告警出口
	InstanceID  string                      // 副本标识（恢复扫描只回收本副本/无主会话；standalone=hostname）
	Plug        *agents.Plugboard           // 专家插拔视图（平台化）；nil=全启用
	Chains      map[string]*agents.ChainDef // 包声明诊断链（平台化编排链数据化）；nil=无链
	MCPDisabled map[string]bool             // 运行时禁用的 MCP server（页面启停）；nil=无
	Pricing     map[string]ModelPricing     // 可选；配置后 llm_usage 计价并累加会话 cost_usd
	IntentModel string                      // 意图路由实际模型名（llm_usage 归因展示/定价键用；空=组件类型兜底）
	StepTimeout time.Duration               // 单环节 LLM 运行上限（0=不限）；到点强制收敛为环节失败，堵「事件不断就永不回收」的无限挂起
}

// Scheduler 确定性编排器（混合双面之编排面——编排必须是代码）。
type Scheduler struct {
	deps atomic.Pointer[Deps] // 平台化热替换：reload/启停后整体原子换新（Swap）

	mu      sync.Mutex
	cancels map[string]context.CancelCauseFunc // 运行中会话的协作式取消句柄（Cancel API 用，带取消原因）
}

// New 构造。
func New(deps Deps) *Scheduler {
	s := &Scheduler{cancels: map[string]context.CancelCauseFunc{}}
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

// Deps 当前依赖集快照拷贝（rebuild 派生新 Deps 的基准）。
func (s *Scheduler) Deps() Deps { return *s.d() }

func (s *Scheduler) logf(format string, args ...any) {
	if s.d().Log != nil {
		s.d().Log.Errorf(format, args...)
	}
}

func (s *Scheduler) instanceID() string { return s.d().InstanceID }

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
	if err := repo.InsertEvent(ctx, s.d().DB, &row); err != nil {
		s.logf("事件落库失败（已丢弃，不进 SSE/审计）: type=%s session=%s err=%v", typ, sessionID, err)
		return
	}
	s.d().Bus.Broadcast(eventbus.Event{
		ID: row.ID, SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
	})
}

// pubStepFinished 环节收口事件（step_finished）：前端据此即时刷新环节状态/耗时——
// 此前环节完成只落库不发事件，控制台状态标签要等会话结束的详情重拉才收敛（存量缺口）。
func (s *Scheduler) pubStepFinished(sid, cid string, stepID uint64, agent, status string) {
	s.pub(sid, cid, &stepID, eventbus.EventStepFinished, "info", map[string]any{"agent": agent, "status": status})
}

// ErrUserCancelled 用户经取消 API 触发的取消原因（WithCancelCause 区分于进程停机的 ctx 取消——
// 停机不落终态，running/waiting_approval 留给恢复循环按搁浅语义收敛）。
var ErrUserCancelled = errors.New("会话被用户取消")

// ErrSteered 用户运行中注入 takeover（接管）：与 ErrUserCancelled 同走 ctx 协作中止，
// 但收尾语义不同——不落 cancelled 终态，而是写环节摘要后回 created 立即续跑
//（spec 2026-09-13-interrupt-insert §4；收尾分流见 HandleTask 尾段两个取消检查点）。
var ErrSteered = errors.New("会话被用户新输入接管")

// reasoningCap 思考/中间答复的单条落库上限（字符）。此前 2000 常把关键推理链掐掉；
// 16K 覆盖绝大多数单轮 thinking，控制 bq_event 与 SSE 回放帧体积（spec 2026-09-09 决策 1）。
const reasoningCap = 16000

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

	db := s.d().DB
	// 消费待编排输入：输入已由认领查询捕获（dispatcher 的 input := sess.PendingInput），
	// 先清后迁——若先迁 running 再清，「迁 running→清列」窗口内接管覆写
	//（SetSessionPendingInput 以 status='running' 为条件）会被清掉。
	_ = repo.ClearSessionPendingInput(ctx, db, sess.SessionID)

	// 认领迁移：零行 = 已被他路接手（dispatcher 与创建方双跑守卫——迁移结果此前被丢弃，
	// 同一会话可能并发产出两套环节/审批单）或已被取消。未接手者不产出任何环节与事件。
	started, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, "created", "running")
	if err != nil {
		return "failed", err
	}
	if !started {
		return "", nil
	}
	// 取消句柄在认领成功后才注册：此前注册在认领前——并发重入时败者（认领零行退出）
	// 的无条件 delete 会把胜者的句柄删掉，运行中会话从此对 Cancel API 不可见。
	s.mu.Lock()
	s.cancels[sess.SessionID] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.cancels, sess.SessionID)
		s.mu.Unlock()
	}()
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionCreated, "info",
		map[string]any{"entry": sess.Entry, "host": sess.Host, "case_id": sess.CaseID})

	// 跨轮对话历史（多轮续跑的记忆面）：喂给 LLM 面（路由语义选路 + 专家 prompt）；
	// 确定性词表匹配仍用原始输入，防历史文本污染硬规则/消歧。
	history := s.dialogueHistory(ctx, sess, input)
	flowInput := input
	if history != "" {
		flowInput = history + "\n\n【本轮用户输入】\n" + input
	}

	// 会话级用量归因：意图路由等环节外 LLM 调用也计入会话（无 StepID，事件不挂环节，
	// agent 标 intent 供账本按环节分解时不落 unknown 桶）；环节内调用在 runner.Run 里覆写。
	ctx = llm.WithAttribution(ctx, llm.Attribution{
		SessionID: sess.SessionID, CaseID: sess.CaseID, Agent: "intent", Model: s.d().IntentModel,
	})

	// 澄清衔接（clarify 有状态化）：上一轮消歧反问后，用户回答先按挂起的关键词做
	// 确定性分支匹配——「安全审计」「看看日志」这类回答直派对应专家，不再赌语义面
	//（此前 mock/确定性模式下此类回答直接降级自答）。未命中（用户换了话题）清掉
	// 挂起态走正常分类。
	var dec Decision
	if pending := strings.TrimSpace(sess.PendingClarify); pending != "" {
		if slug, prio, ok := s.d().Intent.ResolveClarify(pending, input); ok {
			// 插拔兜底闸（spec §4）：clarify 衔接绕过 Classify 决策链，挂起期间专家被禁
			// 时不得直派——转引导话术，插拔语义对旁路同样成立。
			if !s.d().Plug.Enabled(slug) {
				dec = Decision{Priority: "P5", Target: TargetSelf, Source: "clarify",
					Reason:   "澄清目标已停用",
					Question: "您此前澄清指向的「" + slug + "」专家已停用，请重新描述问题或联系管理员启用。",
					Trace: []TraceNode{{Layer: "plug", Label: "插拔闸门（澄清衔接）",
						Detail: slug + " 已停用，转引导话术"}},
				}
			} else {
				dec = Decision{Priority: prio, Target: slug, Source: "clarify",
					Reason: "澄清回答命中消歧「" + pending + "」分支，确定性衔接",
					Trace: []TraceNode{{Layer: "clarify", Label: "澄清回答 → " + slug, Hit: true, Winner: true,
						Detail: "上一轮消歧「" + pending + "」反问的回答，按分支词表确定性匹配"}},
				}
			}
		} else {
			dec = s.classifyFor(ctx, sess, input, history)
		}
		if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, ""); err != nil {
			s.logf("session=%s 清除澄清挂起态失败: %v", sess.SessionID, err)
		}
	} else {
		dec = s.classifyFor(ctx, sess, input, history)
	}
	// 粘性锚点回写（专家粘性会话）：真专家落点绑定/改绑；self/websearch 清空；
	// clarify 反问轮不动（下一轮消解后按落点回写——updatePinned 统一裁决）。
	// 首轮自动粘由此生效：存量会话首轮路由出专家落点后即获得锚点。
	s.updatePinned(ctx, db, sess, dec)
	payload := map[string]any{
		"priority": dec.Priority, "target": dec.Target, "reason": dec.Reason, "source": dec.Source,
	}
	if dec.Question != "" {
		payload["question"] = dec.Question
	}
	if dec.Clarify != "" {
		payload["clarify"] = dec.Clarify
	}
	if len(dec.Options) > 0 {
		payload["options"] = dec.Options
	}
	if dec.Arbitrated {
		payload["arbitrated"] = true
	}
	// 意图槽位（plan/action，含来源与证据）：槽位化后随台账下发，决策复盘可见
	// 「方案意图来自词表还是 LLM」。控制台未识别的 payload 键自动忽略（增量兼容）。
	if len(dec.Slots) > 0 {
		payload["slots"] = dec.Slots
	}
	if dec.Target == TargetSelf && s.d().Search != nil && dec.Action != "clarify" {
		// 概念类且配了检索后端：实际派发 websearch 调研（下方 switch 同路径）。
		// 路由事件如实报实际 target——路由台账与环节树/用量归因对得上账；
		// 决策树同步补一个派发调整节点，落点与台账一致。clarify 例外：反问派发
		// 不改道，target 保持 self。
		// 注意：派发节点必须先 append 再装 payload——map 捕获的是 slice 头，
		// 先装后 append 的节点不进事件（2026-09-12 审查发现的确定性 bug，已修）。
		payload["target"] = TargetWebSearch
		if len(dec.Trace) > 0 {
			dec.Trace = append(dec.Trace, TraceNode{Layer: "dispatch", Label: "调度调整 → " + TargetWebSearch,
				Hit: true, Winner: true, Detail: "概念类且已配置检索后端，改派 websearch 调研"})
		}
	}
	// 决策树留痕：路由决策链每层的 tried/hit/miss（硬规则→消歧→P0 守门→LLM→关键词→兜底），
	// 控制台渲染为决策树；被抢跑分支（LLM 胜出但词表也会命中）是路由复盘的关键证据。
	if len(dec.Trace) > 0 {
		payload["trace"] = dec.Trace
	}
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventIntentRouted, "info", payload)

	var final *protocol.Report
	switch {
	case dec.Action == "clarify": // 消歧失败：反问用户，不做臆测派发；关键词挂起到会话供下一轮确定性衔接
		if dec.Clarify != "" {
			if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, dec.Clarify); err != nil {
				s.logf("session=%s 记录澄清挂起态失败: %v", sess.SessionID, err)
			}
		}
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
		final, err = s.faultChain(ctx, sess, flowInput, dec.WantPlan)
	case dec.Target == TargetPatrol:
		final, err = s.patrolFlow(ctx, sess, flowInput)
	case s.d().Chains != nil && s.d().Chains[dec.Target] != nil:
		// 包声明诊断链（平台化编排链数据化 v1）：链被禁（会话运行中被禁用场景）→
		// 引导话术+插拔留痕，不跑半截链。
		if !s.d().Plug.Enabled(dec.Target) {
			dec.Trace = append(dec.Trace, TraceNode{Layer: "plug", Label: "插拔闸门（链入口）",
				Detail: dec.Target + " 已停用，转引导话术"})
			final = &protocol.Report{
				AgentName: "运维任务调度Agent", Domain: "调度",
				Symptom:    "检测对象：" + sess.Host + "。" + input,
				Conclusion: "您要触发的诊断链「" + dec.Target + "」已被停用，请换一种问法或联系管理员启用。",
				Confidence: protocol.ConfidenceMedium,
				Summary:    "诊断链已停用", Scope: "in",
			}
		} else {
			final, err = s.runPackChain(ctx, sess, flowInput, s.d().Chains[dec.Target], dec.WantPlan)
		}
	case dec.Target == TargetSelf: // P5 概念类：配了检索走 websearch 调研；未配置保持引导话术降级（零环节零 LLM 调用）
		if s.d().Search != nil {
			final, err = s.simpleAgentFlow(ctx, sess, TargetWebSearch, flowInput)
		} else {
			final = &protocol.Report{
				AgentName:  "运维任务调度Agent",
				Domain:     "调度",
				Symptom:    "检测对象：无（概念类问题，不涉及主机）",
				Conclusion: "概念/操作方法类问题：未接入公开资料检索（可在 etc 配置 websearch.base_url 启用 SearXNG 调研），请描述具体主机问题（如「检查本机内存」「检查 SSH 暴力破解风险」「需要 kill 占内存进程的修复方案」）",
				Confidence: protocol.ConfidenceMedium,
				Summary:    "P5 自答：未接入检索，引导话术",
				Scope:      "in",
			}
		}
	default:
		// 路由数据驱动：其余已注册目标一律单 agent 直派。allow 边已在路由表启动校验期保证，
		// 新增专家只改注册表，此处无需新增分支。
		final, err = s.simpleAgentFlow(ctx, sess, dec.Target, flowInput)
	}
	if err != nil {
		switch {
		case context.Cause(ctx) == ErrSteered:
			// 接管：不落终态——写环节摘要后回 created，dispatcher 认领即以接管消息开新一轮
			//（与自动续跑同一管线；迁移只由本协程执行，无双跑窗口）。detached ctx：编排
			// ctx 已取消，GORM 会直接中止查询。
			dctx, dcancel := detachedCtx()
			defer dcancel()
			_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID, steeredReport(dctx, db, sess.SessionID))
			if ok, _ := repo.UpdateSessionStatus(dctx, db, sess.SessionID, "running", "created"); ok {
				s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
					map[string]any{"status": "cancelled", "steered": true, "continued": true})
				return "created", nil
			}
			// 迁移零行 = 他路已接手：不再写任何东西。
			return "", nil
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
	// 成功但已接管：流程产出作废为环节摘要（接管消息才是下一轮主语），回 created 续跑。
	if context.Cause(ctx) == ErrSteered {
		dctx, dcancel := detachedCtx()
		defer dcancel()
		_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID, steeredReport(dctx, db, sess.SessionID))
		if ok, _ := repo.UpdateSessionStatus(dctx, db, sess.SessionID, "running", "created"); ok {
			s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
				map[string]any{"status": "cancelled", "steered": true, "continued": true})
			return "created", nil
		}
		return "", nil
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
	// 编排期间有新注入（QueueSessionInput 排队）：本轮报告落库后不落终态，回到 created
	// 让 dispatcher 认领续跑下一轮（历史经 dialogueHistory 进入下一轮 LLM 面）。
	// 仅成功路径自动续跑——失败路径落 failed 让用户显式补充后重试，避免坏场景无限重跑。
	if s.queuedInput(ctx, sess.SessionID) != "" {
		if ok, _ := repo.UpdateSessionStatus(ctx, db, sess.SessionID, "running", "created"); ok {
			s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
				map[string]any{"status": "succeeded", "continued": true})
			return "created", nil
		}
	}
	_, _ = repo.UpdateSessionStatus(ctx, db, sess.SessionID, "running", "succeeded")
	finished := map[string]any{"status": "succeeded"}
	// 处置验证未通过：链路完成但结果存疑——终态事件带 needs_review 供前端/下游标"待人工复核"。
	if final.Domain == "验证" && final.Confidence == protocol.ConfidenceLow {
		finished["needs_review"] = true
	}
	// 环节失败但链路降级走完（bottom gate 占位续行）：会话终态仍 succeeded，但结果由
	// 降级内容拼合——同样置 needs_review 显性化（host 交互审查附带发现「step failed
	// 会话仍标 succeeded」的收口；终态语义不引入新状态，只加复核标志）。
	if steps, serr := repo.ListStepsBySession(ctx, db, sess.SessionID); serr == nil {
		for _, st := range steps {
			if st.Status == string(statemachine.StatusFailed) {
				finished["needs_review"] = true
				break
			}
		}
	}
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info", finished)
	return "succeeded", nil
}

// classifyFor 会话感知分类：绑定专家的会话走粘性路径（硬规则→P0→粘性判定→出域全量链，
// spec 2026-09-13-expert-pinned-session §2），其余（含锚点为空白格）走全量决策链。
// clarify 挂起的确定性衔接在 HandleTask 中先于本方法处理——其直派优先于粘性。
func (s *Scheduler) classifyFor(ctx context.Context, sess *model.Session, input string, history string) Decision {
	if pinned := strings.TrimSpace(sess.PinnedExpert); pinned != "" {
		return s.d().Intent.ClassifyPinned(ctx, input, pinned, history)
	}
	return s.d().Intent.Classify(ctx, input, history)
}

// updatePinned 粘性锚点回写裁决：真专家 slug（非 self/websearch）→ 绑定；其余清空；
// clarify 反问轮不动（反问本身不改话题归属，下一轮消解落点经本方法自然回绑——含
// 消解目标被停用转引导话术时落 self 清空锚点，语义正确）；与现值相同不写库。
// 失败仅告警——锚点是优化不丢功能，下轮大不了重路由。
func (s *Scheduler) updatePinned(ctx context.Context, db *gorm.DB, sess *model.Session, dec Decision) {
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
