package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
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
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/search"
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
	Pool        *agentkitmcp.Pool       // 真执行用（RealRun 取 shell_execute）；nil 时回退 dry-run
	Search      search.Service          // P5 概念类兜底检索（SearXNG）；nil 时概念类走引导话术降级
	Log         Logger                  // 可选；事件落库失败/panic 等引擎侧告警出口
	InstanceID  string                  // 副本标识（恢复扫描只回收本副本/无主会话；standalone=hostname）
	Plug        *agents.Plugboard       // 专家插拔视图（平台化）；nil=全启用
	Chains      map[string]*agents.ChainDef // 包声明诊断链（平台化编排链数据化）；nil=无链
	MCPDisabled map[string]bool             // 运行时禁用的 MCP server（页面启停）；nil=无
	Pricing     map[string]ModelPricing // 可选；配置后 llm_usage 计价并累加会话 cost_usd
	IntentModel string                  // 意图路由实际模型名（llm_usage 归因展示/定价键用；空=组件类型兜底）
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

	// 消费待编排输入：输入已随 input 参数进入本轮，清列后收尾的自动续跑只会对
	// 「编排期间新注入」的补充生效（多轮排队语义，见 session_svc.InjectInput）。
	_ = repo.ClearSessionPendingInput(ctx, db, sess.SessionID)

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
					Reason: "澄清目标已停用",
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
			dec = s.d().Intent.Classify(ctx, input, history)
		}
		if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, ""); err != nil {
			s.logf("session=%s 清除澄清挂起态失败: %v", sess.SessionID, err)
		}
	} else {
		dec = s.d().Intent.Classify(ctx, input, history)
	}
	payload := map[string]any{
		"priority": dec.Priority, "target": dec.Target, "reason": dec.Reason, "source": dec.Source,
	}
	if dec.Question != "" {
		payload["question"] = dec.Question
	}
	if dec.Clarify != "" {
		payload["clarify"] = dec.Clarify
	}
	// 决策树留痕：路由决策链每层的 tried/hit/miss（硬规则→消歧→P0 守门→LLM→关键词→兜底），
	// 控制台渲染为决策树；被抢跑分支（LLM 胜出但词表也会命中）是路由复盘的关键证据。
	if len(dec.Trace) > 0 {
		payload["trace"] = dec.Trace
	}
	if dec.Target == TargetSelf && s.d().Search != nil && dec.Action != "clarify" {
		// 概念类且配了检索后端：实际派发 websearch 调研（下方 switch 同路径）。
		// 路由事件如实报实际 target——路由台账与环节树/用量归因对得上账；
		// 决策树同步补一个派发调整节点，落点与台账一致。clarify 例外：反问派发
		// 不改道，target 保持 self。
		payload["target"] = TargetWebSearch
		if len(dec.Trace) > 0 {
			dec.Trace = append(dec.Trace, TraceNode{Layer: "dispatch", Label: "调度调整 → " + TargetWebSearch,
				Hit: true, Winner: true, Detail: "概念类且已配置检索后端，改派 websearch 调研"})
		}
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
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info", finished)
	return "succeeded", nil
}

// 对话历史组装上限：近 8 条用户输入（单条截 300 字）+ 上一轮结论（截 1600 字）。
const (
	histMaxTurns   = 8
	histMaxTurnLen = 300
	histMaxReport  = 1600
)

// dialogueHistory 跨轮对话历史（多轮续跑的记忆面）：此前各轮用户输入 + 上一轮系统结论。
// 只喂 LLM 面；确定性词表匹配仍用原始输入（历史文本里的「执行」「检查」等词进词表层
// 会把任意追问误判成处置/巡检意图）。首轮（无 FinalReport）返回空。
func (s *Scheduler) dialogueHistory(ctx context.Context, sess *model.Session, curInput string) string {
	if sess.FinalReport == "" {
		return ""
	}
	evs, err := repo.ListEventsByType(ctx, s.d().DB, sess.SessionID, eventbus.EventUserInput, histMaxTurns+1)
	if err != nil {
		return ""
	}
	// 末一条即本轮输入（svc 在注入时发布恰好一次）：历史只保留此前各轮。
	if n := len(evs); n > 0 && userInputText(evs[n-1]) == strings.TrimSpace(curInput) {
		evs = evs[:n-1]
	}
	if len(evs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("【历史对话】")
	for _, ev := range evs {
		b.WriteString("\n用户：")
		b.WriteString(strutil.Truncate(userInputText(ev), histMaxTurnLen))
	}
	b.WriteString("\n上一轮系统结论：")
	b.WriteString(strutil.Truncate(strings.TrimSpace(sess.FinalReport), histMaxReport))
	return b.String()
}

// userInputText 从 user_input 事件 payload 取文本。
func userInputText(ev model.Event) string {
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return ""
	}
	return strings.TrimSpace(p.Text)
}

// queuedInput 编排期间新排队的注入文本（收尾自动续跑判定用）。
func (s *Scheduler) queuedInput(ctx context.Context, sessionID string) string {
	got, err := repo.GetSession(ctx, s.d().DB, sessionID)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(got.PendingInput)
}

// PublishUserInput 用户输入事件出口（SessionSvc 创建/注入时调用）：用户侧对话留痕——
// 时间线可见，且是下一轮跨轮历史（dialogueHistory）的数据源。queued=true 表示运行中
// 注入排队（本轮不消费，本轮成功收尾后自动续跑）。
func (s *Scheduler) PublishUserInput(sessionID, caseID, text string, queued bool) {
	payload := map[string]any{"text": strutil.Truncate(text, 2000)}
	if queued {
		payload["queued"] = true
	}
	s.pub(sessionID, caseID, nil, eventbus.EventUserInput, "info", payload)
}

// PublishUsage llm_usage 事件唯一出口（eino callbacks 在 LLM 调用结束的线程上同步回调）：
// 先累加会话汇总三列（C2，列表页零成本显示成本摘要——用量已真实发生，先记账再广播），
// 再走 pub() 落库+广播。两写非同一事务：崩溃窗口内汇总列与事件流可能偏差一帧，明细以事件流为准。
func (s *Scheduler) PublishUsage(rec llm.UsageRecord) {
	payload := map[string]any{
		"agent": rec.Agent, "model": rec.Model,
		"prompt_tokens": rec.PromptTokens, "completion_tokens": rec.CompletionTokens,
		"total_tokens": rec.TotalTokens, "cached_tokens": rec.CachedTokens,
		"reasoning_tokens": rec.ReasoningTokens, "duration_ms": rec.DurationMS,
	}
	cost := s.priceOf(rec.Model, rec.PromptTokens, rec.CompletionTokens)
	if cost > 0 {
		payload["cost_usd"] = cost
	}
	if rec.FinishReason != "" {
		payload["finish_reason"] = rec.FinishReason
	}
	if rec.Iteration > 0 {
		payload["iteration"] = rec.Iteration
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := repo.AddSessionUsage(ctx, s.d().DB, rec.SessionID,
		int64(rec.PromptTokens), int64(rec.CompletionTokens), cost); err != nil {
		s.logf("会话用量累加失败: session=%s err=%v", rec.SessionID, err)
	}
	s.pub(rec.SessionID, rec.CaseID, rec.StepID, eventbus.EventLLMUsage, "info", payload)
}

// priceOf 按模型名匹配定价表估算单次调用成本（USD；未配价返回 0，不阻塞记账）。
// 精确匹配优先，未命中回落最长前缀（模型名带版本/日期后缀时定价键可只写主干）。
func (s *Scheduler) priceOf(model string, prompt, completion int) float64 {
	p, ok := s.d().Pricing[model]
	if !ok {
		bestLen := 0
		for prefix, cand := range s.d().Pricing {
			if len(prefix) > bestLen && strings.HasPrefix(model, prefix) {
				p, bestLen = cand, len(prefix)
			}
		}
		if bestLen == 0 {
			return 0
		}
	}
	return (float64(prompt)*p.InputPerM + float64(completion)*p.OutputPerM) / 1e6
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
	_ = repo.SetSessionFinalReport(dctx, s.d().DB, sess.SessionID, "## 会话失败\n\n"+perr.Error())
	_, _ = repo.UpdateSessionStatus(dctx, s.d().DB, sess.SessionID, "", "failed")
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

// runFanoutChild 扇出子协程体（faultChain 子诊断 / patrolFlow 并行采集共用）：
// runAgentStep 失败降级为该子域的 degradedReport，panic 就地收敛——recoverPanic 只护
// HandleTask 主协程，扇出协程里的 panic（SDK 回调/事件载荷）若不接住会杀死整个进程，
// 所有在编会话（含 waiting_approval）同时搁浅。
func (s *Scheduler) runFanoutChild(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int) (rep *protocol.Report) {
	defer func() {
		if r := recover(); r != nil {
			s.logf("session=%s 子环节 %s panic 就地收敛: %v\n%s", sess.SessionID, slug, r, debug.Stack())
			d := degradedReport(slug, fmt.Errorf("子环节 panic: %v", r))
			rep = &d
		}
	}()
	_, r, err := s.runAgentStep(ctx, sess, parent, seq, caller, slug, stepType, instruction, depth, nil)
	if err != nil || r == nil {
		d := degradedReport(slug, fmt.Errorf("子环节失败: %v", err))
		return &d
	}
	return r
}

// runAgentStep 创建环节 → Guard 校验 → 派发（stub/llm）→ 协议校验 → 落报告。
// 派发被拒：返回错误（不转述不降级）；LLM 运行失败：降级低置信占位（不阻塞聚合、不编造）。
func (s *Scheduler) runAgentStep(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int, artifacts []protocol.Report) (*model.CaseStep, *protocol.Report, error) {
	db := s.d().DB
	def, ok := s.d().Reg.Get(slug)
	if !ok {
		return nil, nil, fmt.Errorf("未注册的 agent: %s", slug)
	}

	// 插拔兜底闸（spec §4 闸门 4·最后防线）：所有 agent 步骤的公共入口统一拦截——覆盖
	// 链内子步骤、clarify 衔接与竞态窗口（意图路由后、派发前被禁用）。与 Guard-deny 同构：
	// 建环节→留痕→失败收尾，不转述不静默；调用方按既有 degraded 语义收敛，不阻塞链条。
	if !s.d().Plug.Enabled(slug) {
		step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: parent,
			Seq: seq, AgentSlug: slug, StepType: stepType, Depth: depth, Status: "created"}
		if err := repo.CreateStep(ctx, db, step); err != nil {
			return nil, nil, fmt.Errorf("创建环节失败: %w", err)
		}
		stepID := step.ID
		s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventDispatchDenied, "error", map[string]any{
			"caller": caller, "callee": slug, "reason": "disabled_by_operator",
			"policy": "专家已被管理员停用；skip 留痕，不阻塞链条",
		})
		_, _ = repo.SetStepError(ctx, db, stepID, "专家已被停用（plug gate）")
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, slug, "failed")
		return step, nil, fmt.Errorf("专家 %s 已被停用", slug)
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
	if err := s.d().Guard.Assert(caller, slug, depth); err != nil {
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
		s.pubStepFinished(sid, cid, stepID, slug, "failed")
		return step, nil, err
	}
	if _, err := repo.TransitionStep(ctx, db, stepID, "created", "running"); err != nil {
		return step, nil, fmt.Errorf("环节启动失败: %w", err)
	}
	s.pub(sid, cid, &stepID, eventbus.EventStepStarted, "info", map[string]any{"agent": slug, "depth": depth})

	// host 硬约束（实弹复盘 2026-09-09）：会话主机非本机时写死进指令——仅靠 runner 的
	// 「目标机」行约束不住真实模型，专家曾把 host 省成 localhost，在 bianque 所在机器
	// （macOS）上采集后自报"平台不匹配"。本机/回环会话不注入（localhost 语义本就正确）。
	if h := strings.TrimSpace(sess.Host); h != "" && h != "localhost" && h != "127.0.0.1" {
		instruction = fmt.Sprintf("%s\n\n目标主机：%s——所有工具调用必须显式带 host=%q，禁止用 localhost 或本机采集替代。", instruction, h, h)
	}

	var report *protocol.Report
	var runErr error
	switch def.Kind {
	case agents.KindStub:
		sr := StubReport(def.Name, stubDomain(slug))
		report = &sr
	case agents.KindLLM:
		// 过程事件按"LLM 轮次"组织（DeepSeek 思维链形态的前提）：同一 assistant
		// 消息的 reasoning/tool_call 同轮（counted 去重），tool_result 收口后进下一轮。
		// tool_call/tool_result 经 call_id FIFO 配对（agentrun 事件无原生 ID，并行专家
		// 场景靠相邻顺序渲染会张冠李戴），并记起点算单次工具耗时。
		round := 0
		counted := false
		pairer := newToolPairer()
		report, runErr = s.d().Runner.Run(ctx, runner.RunRequest{
			AgentSlug: slug, CaseID: cid, SessionID: sid, Depth: depth, StepID: stepID,
			Instruction: instruction, Host: sess.Host, Artifacts: artifacts,
			OnEvent: func(ev agentrun.Event) {
				// 执行过程全量可观测（bq_event / SSE）：思考 / 中间答复 / 工具调用（含参数与 call_id）/ 工具返回（含耗时）。
				switch ev.Type {
				case agentrun.EventReasoning:
					if !counted {
						round, counted = round+1, true
					}
					s.pub(sid, cid, &stepID, eventbus.EventReasoning, "info", map[string]any{
						"agent": slug, "iteration": round, "text": strutil.Truncate(ev.Text, reasoningCap)})
				case agentrun.EventText:
					if !counted {
						round, counted = round+1, true
					}
					s.pub(sid, cid, &stepID, eventbus.EventAgentText, "info", map[string]any{
						"agent": slug, "iteration": round, "text": strutil.Truncate(ev.Text, reasoningCap)})
				case agentrun.EventToolCall:
					if !counted {
						round, counted = round+1, true
					}
					s.pub(sid, cid, &stepID, eventbus.EventToolCall, "info", map[string]any{
						"agent": slug, "iteration": round, "tool": ev.Tool,
						"call_id": pairer.call(ev.Tool), "args": strutil.Truncate(ev.Args, 500)})
				case agentrun.EventToolResult:
					counted = false
					payload := map[string]any{
						"agent": slug, "tool": ev.Tool, "result": strutil.Truncate(ev.Text, 2000),
					}
					if callID, start := pairer.result(ev.Tool); callID != "" {
						payload["call_id"] = callID
						payload["latency_ms"] = time.Since(start).Milliseconds()
					}
					s.pub(sid, cid, &stepID, eventbus.EventToolResult, "info", payload)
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
		s.pubStepFinished(sid, cid, stepID, slug, "failed")
		dr := degradedReport(def.Name, runErr)
		report = &dr
	} else {
		raw, _ := json.Marshal(report)
		_ = repo.SetStepReport(ctx, db, stepID, raw)
		_, _ = repo.TransitionStep(ctx, db, stepID, "running", "succeeded")
		s.pubStepFinished(sid, cid, stepID, slug, "succeeded")
		s.pub(sid, cid, &stepID, eventbus.EventReportValidated, "info",
			map[string]any{"agent": slug, "confidence": report.Confidence})
	}
	return step, report, nil
}

// fanoutChild 并行扇出子环节（巡检多域采集 / 故障链子诊断共用形态）。
type fanoutChild struct{ slug, instruction string }

// faultChain 故障诊断链（确定性编排）：并行专业诊断 → N→1 聚合 → 方案 → 审批 → 执行 → 验证。
func (s *Scheduler) faultChain(ctx context.Context, sess *model.Session, input string, wantPlan bool) (*protocol.Report, error) {
	// ① 诊断环节（readonly；workflow/fault-diagnosis 作为聚合者）。
	diagStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: "workflow/fault-diagnosis", StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, diagStep); err != nil {
		return nil, fmt.Errorf("创建诊断环节失败: %w", err)
	}
	diagID := diagStep.ID
	_, _ = repo.TransitionStep(ctx, s.d().DB, diagID, "created", "running")
	s.pub(sess.SessionID, sess.CaseID, &diagID, eventbus.EventStepStarted, "info", map[string]any{"agent": "workflow/fault-diagnosis"})

	children, _ := s.filterDisabled([]fanoutChild{
		{"specialists/memory-analysis", input},
		{"specialists/io-analysis", input},
		{"specialists/network-analysis", input},
		{"platform/ask-ops", "采集与问题相关的性能快照、日志与进程事实：" + input},
	})
	results := make([]protocol.Report, len(children))
	var wg sync.WaitGroup
	for i, c := range children {
		wg.Add(1)
		go func(i int, c fanoutChild) {
			defer wg.Done()
			results[i] = *s.runFanoutChild(ctx, sess, &diagID, i+1,
				"workflow/fault-diagnosis", c.slug, "readonly", c.instruction, 2)
		}(i, c)
	}
	wg.Wait()

	diagReport := Aggregate("workflow/fault-diagnosis", results)
	diagReport.Symptom = "检测对象：" + sess.Host + "。" + input
	if raw, err := json.Marshal(diagReport); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, diagID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, diagID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, diagID, "workflow/fault-diagnosis", "succeeded")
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
		if err := repo.CreateStep(ctx, s.d().DB, apStep); err != nil {
			return nil, err
		}
		if _, err := repo.TransitionStep(ctx, s.d().DB, apStep.ID, "created", "running"); err != nil {
			return nil, fmt.Errorf("审批环节启动失败: %w", err)
		}
		if ok, err := repo.TransitionStep(ctx, s.d().DB, apStep.ID, "running", "waiting_approval"); err != nil || !ok {
			_, _ = repo.SetStepError(ctx, s.d().DB, apStep.ID, "进入等待审批态失败")
			s.pubStepFinished(sess.SessionID, sess.CaseID, apStep.ID, "compliance/change-control", "failed")
			return nil, fmt.Errorf("审批环节进入等待态失败（ok=%v err=%v）", ok, err)
		}
		approvalID, err := s.d().Gate.Submit(ctx, sess, apStep, plan, llmRisk, llmAssessment)
		if err != nil {
			return nil, fmt.Errorf("提交审批失败: %w", err)
		}
		_, _ = repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, "running", "waiting_approval")
		s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventApprovalRequested, "info",
			map[string]any{"approval_id": approvalID, "risk_level": riskLevel(plan), "request_type": plan.RequestType,
				"host": sess.Host}) // host 上事件：审批卡/时间线须能展示"命令将在哪台机器执行"

		status, execToken, note, err := s.d().Gate.AwaitDecision(ctx, approvalID)
		_, _ = repo.UpdateSessionStatus(ctx, s.d().DB, sess.SessionID, "waiting_approval", "running")
		if err != nil {
			// 决策读取失败（用户取消/停机/DB 抖动）：环节必须收尾防搁浅——写入用脱离 ctx，
			// 取消/停机场景编排 ctx 已中止，GORM 直接丢写，环节行会永久停在 waiting_approval
			//（台账与事件流矛盾，会话终态后也不再被恢复循环扫描）。用户取消落 cancelled
			//（状态机合法迁移），其余场景迁移 failed 会被状态机拒绝、以 SetStepError 记账兜底。
			dctx, dcancel := detachedCtx()
			defer dcancel()
			stepStatus := "failed"
			if context.Cause(ctx) == ErrUserCancelled {
				stepStatus = "cancelled"
			}
			_, _ = repo.SetStepError(dctx, s.d().DB, apStep.ID, "等待审批失败: "+err.Error())
			if _, terr := repo.TransitionStep(dctx, s.d().DB, apStep.ID, "waiting_approval", stepStatus); terr != nil {
				s.logf("审批环节收尾迁移失败: approval=%s → %s: %v", approvalID, stepStatus, terr)
			}
			s.pubStepFinished(sess.SessionID, sess.CaseID, apStep.ID, "compliance/change-control", stepStatus)
			return nil, fmt.Errorf("等待审批失败: %w", err)
		}
		if _, err := repo.TransitionStep(ctx, s.d().DB, apStep.ID, "waiting_approval", approvalToStep(status)); err != nil {
			s.logf("审批环节终态迁移失败: approval=%s status=%s err=%v", approvalID, status, err)
		}
		s.pubStepFinished(sess.SessionID, sess.CaseID, apStep.ID, "compliance/change-control", approvalToStep(status))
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
		StepType: "execute", Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, execStep); err != nil {
		return nil, err
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, execStep.ID, "created", "running")
	pub := func(typ, level string, payload map[string]any) {
		s.pub(sess.SessionID, sess.CaseID, &execStep.ID, typ, level, payload)
	}
	var exec *protocol.Report
	var snaps []executors.Snapshots
	if s.d().Pool != nil {
		shellTool, terr := s.toolsForServer(ctx, "terminal-assistant", []string{"shell_execute"})
		if terr != nil {
			_, _ = repo.SetStepError(ctx, s.d().DB, execStep.ID, terr.Error())
			s.pubStepFinished(sess.SessionID, sess.CaseID, execStep.ID, "workflow/heal-execute", "failed")
			return nil, fmt.Errorf("取执行工具失败: %w", terr)
		}
		inv, iok := shellTool.(tool.InvokableTool)
		if !iok {
			// 类型断言失败同失败路径收尾：漏掉会把环节行永久留在 running（僵尸态）
			_, _ = repo.SetStepError(ctx, s.d().DB, execStep.ID, "shell_execute 不是可调用工具")
			s.pubStepFinished(sess.SessionID, sess.CaseID, execStep.ID, "workflow/heal-execute", "failed")
			return nil, fmt.Errorf("shell_execute 不是可调用工具")
		}
		inv = runner.WithTimeout(inv) // 真执行与 agent 采集面同防护：远端命令挂起不冻结会话协程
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
		exec, err = executors.DryRun(ctx, plan, func(typ, level string, payload map[string]any) {
			payload["host"] = sess.Host // 演练事件同样标注目标机（与 RealRun 事件字段对齐）
			pub(typ, level, payload)
		})
	}
	if err != nil {
		_, _ = repo.SetStepError(ctx, s.d().DB, execStep.ID, err.Error())
		s.pubStepFinished(sess.SessionID, sess.CaseID, execStep.ID, "workflow/heal-execute", "failed")
		return nil, fmt.Errorf("执行失败: %w", err)
	}
	if raw, jerr := json.Marshal(exec); jerr == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, execStep.ID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, execStep.ID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, execStep.ID, "workflow/heal-execute", "succeeded")

	// 验证环节：change-control → post-verify。
	if err := s.d().Guard.Assert("compliance/change-control", "compliance/post-verify", 2); err != nil {
		return nil, fmt.Errorf("验证派发被拓扑拒绝: %w", err)
	}
	verify := executors.VerifyReport(plan, exec, snaps...)
	vStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStepID, Seq: 5, AgentSlug: "compliance/post-verify",
		StepType: "verify", Depth: 2, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, vStep); err != nil {
		return nil, err
	}
	if raw, err := json.Marshal(verify); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, vStep.ID, raw)
	}
	if _, err := repo.TransitionStep(ctx, s.d().DB, vStep.ID, "created", "running"); err != nil {
		return nil, fmt.Errorf("验证环节启动失败: %w", err)
	}
	// created→succeeded 是转移表非法转移（守卫接线后会 0 行落空，环节永远停在 created）：
	// 走 created→running→succeeded 标准两段。失败语义显性化：验证未通过/未验证（低置信）
	// 时环节落 failed（环节树红叉可见），不再一律 succeeded——正文诚实但状态层全绿，
	// 只看状态的下游自动化完全不可见失败。
	vStatus := "succeeded"
	if verify.Confidence == protocol.ConfidenceLow {
		vStatus = "failed"
	}
	if _, err := repo.TransitionStep(ctx, s.d().DB, vStep.ID, "running", vStatus); err != nil {
		return nil, fmt.Errorf("验证环节收敛失败: %w", err)
	}
	s.pubStepFinished(sess.SessionID, sess.CaseID, vStep.ID, "compliance/post-verify", vStatus)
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
	db := s.d().DB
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
			// 并行重入执行尾段：同步跑完一个会话的执行+验证（单步 120s 超时 × N 步 + 前后
			// 快照）会独占恢复循环数分钟，饿死其余搁浅会话的收敛。认领（条件迁移）在
			// resumeApproved 内完成，多副本/重入安全；停机时 goroutine 随 ctx 中止，
			// running 会话留给 RecoverInterrupted 按事件静默收敛。
			go s.resumeApproved(ctx, db, sess, a)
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
	db := s.d().DB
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
	s.pubStepFinished(sess.SessionID, sess.CaseID, a.StepID, "compliance/change-control", "approved")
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
	status, token, _, err := s.d().Gate.AwaitDecision(ctx, a.ApprovalID) // approved → 立即返回推导 token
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
	_, _ = repo.FinalizeSession(ctx, s.d().DB, sess.SessionID, "running", "failed", "## 会话失败\n\n"+err.Error())
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": err.Error()})
}

// toolsForServer 从 MCP 池取指定 server 的工具（真执行用）。
func (s *Scheduler) toolsForServer(ctx context.Context, server string, allow []string) (tool.BaseTool, error) {
	if s.d().Pool == nil {
		return nil, fmt.Errorf("MCP 池未装配")
	}
	specs := []agentkitmcp.ToolSpec{{Server: server, Allow: allow}}
	tools, err := s.d().Pool.Tools(ctx, specs)
	if err != nil {
		return nil, err
	}
	if len(tools) == 0 {
		return nil, fmt.Errorf("server %q 未返回工具", server)
	}
	return tools[0], nil
}

// collectSnapshot 采集目标机性能快照原文（ask-ops get_performance_snapshot，只读），
// 供 post-verify 前后对比。仅增益证据：任何失败返回空串，不阻塞执行链、不影响步骤级判定。
func (s *Scheduler) collectSnapshot(ctx context.Context, host string) string {
	snapTool, err := s.toolsForServer(ctx, "ask-ops", []string{"get_performance_snapshot"})
	if err != nil {
		return ""
	}
	inv, ok := snapTool.(tool.InvokableTool)
	if !ok {
		return ""
	}
	args, _ := json.Marshal(map[string]any{"host": host})
	raw, err := runner.WithTimeout(inv).InvokableRun(ctx, string(args))
	if err != nil {
		return ""
	}
	return protocol.UnwrapMCPText(raw)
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
	if err := repo.CreateStep(ctx, s.d().DB, patrolStep); err != nil {
		return nil, fmt.Errorf("创建巡检环节失败: %w", err)
	}
	patrolID := patrolStep.ID
	_, _ = repo.TransitionStep(ctx, s.d().DB, patrolID, "created", "running")

	domains := []fanoutChild{
		{"specialists/security-assistant", "安全基线巡检：security-switch/SELinux/审计/认证/SSH 配置"},
		{"specialists/memory-analysis", "内存维度巡检"},
		{"specialists/io-analysis", "IO 与存储维度巡检"},
		{"specialists/network-analysis", "网络维度巡检"},
	}
	// 巡检域裁剪：单域问题不值得全身体检（实弹复盘 2026-09-09：LLM 把"负载曲线"判进
	// 巡检入口，5 域全量 248k tok 换一份相关报告）。词表 = agents.yaml symptoms，无硬编码。
	children := append([]fanoutChild{{"platform/ask-ops", "巡检采集：性能快照、系统清单、日志设施状态。巡检诉求：" + input}},
		trimPatrolDomains(s.d().Reg.Routing(), input, domains)...)
	children, patrolSkipped := s.filterDisabled(children)
	// 裁剪留痕：实际要跑的子域清单随 step_started 落台账——审计时看得出巡检为何只有 N 个子环节。
	domainsRun := make([]string, len(children))
	for i, c := range children {
		domainsRun[i] = c.slug
	}
	s.pub(sess.SessionID, sess.CaseID, &patrolID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": "workflow/system-patrol", "domains": domainsRun})
	results := make([]protocol.Report, len(children))
	var wg sync.WaitGroup
	for i, c := range children {
		wg.Add(1)
		go func(i int, c fanoutChild) {
			defer wg.Done()
			results[i] = *s.runFanoutChild(ctx, sess, &patrolID, i+1,
				"workflow/system-patrol", c.slug, "readonly", c.instruction, 2)
		}(i, c)
	}
	wg.Wait()

	report := Aggregate("workflow/system-patrol", results)
	report.Symptom = "检测对象：" + sess.Host + "。" + input
	report.Domain = "巡检"
	if len(patrolSkipped) > 0 {
		report.Summary += "（已停用跳过：" + strings.Join(patrolSkipped, "、") + "）"
	}
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, patrolID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, patrolID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, patrolID, "workflow/system-patrol", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &patrolID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": report.Confidence, "anomalies": len(report.Evidence)})
	return &report, nil
}

// runPackChain 包声明诊断链（编排链数据化 v1）：线性只读步骤 + 聚合报告；
// wantPlan 或聚合建议执行时自动衔接平台治理闭环（planAndApprove：方案→风险评估→
// 审批→执行→验证——治理环节不归包管）。失败/被禁步骤降级占位不阻塞（bottom gate
// 已建行留痕），与扇出 degraded 同语义。
func (s *Scheduler) runPackChain(ctx context.Context, sess *model.Session, input string,
	ch *agents.ChainDef, wantPlan bool) (*protocol.Report, error) {
	top := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: ch.Slug, StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, top); err != nil {
		return nil, fmt.Errorf("创建链环节失败: %w", err)
	}
	topID := top.ID
	_, _ = repo.TransitionStep(ctx, s.d().DB, topID, "created", "running")
	s.pub(sess.SessionID, sess.CaseID, &topID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": ch.Slug, "steps": len(ch.Steps)})

	var chain []protocol.Report
	for i, st := range ch.Steps {
		instruction := strings.ReplaceAll(st.Instruction, "{{input}}", input)
		_, rep, err := s.runAgentStep(ctx, sess, &topID, i+1, ch.Slug, st.Agent, "readonly", instruction, 2, chain)
		if err != nil || rep == nil {
			chain = append(chain, degradedReport(st.Agent, fmt.Errorf("步骤失败: %v", err)))
			continue
		}
		chain = append(chain, *rep)
	}

	report := Aggregate(ch.Slug, chain)
	report.Symptom = "检测对象：" + sess.Host + "。" + input
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, topID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, topID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, topID, ch.Slug, "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &topID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": report.Confidence, "evidence": len(report.Evidence)})

	hasExec := report.Recommendation != nil && report.Recommendation.Action != protocol.ActionNone
	if !wantPlan && !hasExec {
		return &report, nil
	}
	plan, err := s.planAndApprove(ctx, sess, input, chain)
	if err != nil {
		return nil, err
	}
	final := *plan
	final.Evidence = append(append([]protocol.Evidence{}, report.Evidence...), plan.Evidence...)
	final.ExecutedSteps = append(report.ExecutedSteps, plan.ExecutedSteps...)
	return &final, nil
}

// trimPatrolDomains 巡检域裁剪：输入命中哪些专家的症状词就只巡哪些域；
// 无命中（真全身体检）或全域命中 → 原样全量。symptoms 允许泛词，作裁剪判据正合适；
// 路由层已保证进巡检的输入不含强域意图（强域词在更高优先级直派专家），这里兜的是
// LLM 语义面把单域查询误判进巡检的场景。
func trimPatrolDomains(tbl *agents.RoutingTable, input string, domains []fanoutChild) []fanoutChild {
	lower := strings.ToLower(input)
	var hit []fanoutChild
	for _, c := range domains {
		if tbl.SymptomsHit(c.slug, lower) {
			hit = append(hit, c)
		}
	}
	if len(hit) == 0 || len(hit) == len(domains) {
		return domains
	}
	return hit
}

// filterDisabled 插拔闸门 3（扇出构建）：被禁成员直接剔除，返回跳过清单供报告标注
//（巡检 5 域禁 2 域跑 3 域；spec §4）。
func (s *Scheduler) filterDisabled(children []fanoutChild) ([]fanoutChild, []string) {
	var kept []fanoutChild
	var skipped []string
	for _, c := range children {
		if !s.d().Plug.Enabled(c.slug) {
			skipped = append(skipped, c.slug)
			continue
		}
		kept = append(kept, c)
	}
	return kept, skipped
}
