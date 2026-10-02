package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
	routerkit "git.enjoye.top/enjoydream/agentkit/router"
	einomodel "github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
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
	// MintExecToken 派发时现签执行凭据（批次九十四）：绑定 approvalID/host/单条命令
	// cmd_hash/nonce/短时效，交 ask-ops run_approved_command 逐字校验——
	// approve-what-you-execute。只传不存；一次性由 ConsumeToken（先核销后派发）
	// 与工具侧 nonce 消费共同保证。审批单须已 approved。
	MintExecToken(ctx context.Context, approvalID, host string, cmds []string) (string, error)
	// HasSamePlanHash 该案例是否已提交过相同方案哈希（防驳回后原样重提）。
	HasSamePlanHash(ctx context.Context, caseID, planHash string) (bool, error)
	// DecideSystem 操作审计门的策略代批（auto/full 矩阵放行）：决策者=system_policy，
	// 审批单/事件/token 与人工决策同一语义。L4/过期单由实现内部拒绝。
	DecideSystem(ctx context.Context, approvalID, decision, reason string) (bool, error)
}

// ModelPricing 单模型定价（USD / 1M tokens；来自 conf llm.pricing，键=模型名精确匹配）。
type ModelPricing struct {
	InputPerM  float64
	OutputPerM float64
}

// Deps 调度器依赖。
type Deps struct {
	DB             *gorm.DB
	Reg            *agents.Registry
	Guard          *dispatch.Guard
	Runner         *runner.Runner
	Bus            *eventbus.Bus
	Intent         *IntentRouter
	Gate           ApprovalGate
	PolicyGate     *policy.Gate                // 操作审计门（spec 2026-09-14-policy-modes-audit-gate-design）；nil=内置缺省门（confirm 语义）
	Pool           *agentkitmcp.Pool           // 真执行用（RealRun 取 shell_execute）；nil 时回退 dry-run
	Search         search.Service              // P5 概念类兜底检索（SearXNG）；nil 时概念类走引导话术降级
	Log            Logger                      // 可选；事件落库失败/panic 等引擎侧告警出口
	InstanceID     string                      // 副本标识（恢复扫描只回收本副本/无主会话；standalone=hostname）
	Plug           *agents.Plugboard           // 专家插拔视图（平台化）；nil=全启用
	Chains         map[string]*agents.ChainDef // 包声明诊断链（平台化编排链数据化）；nil=无链
	MCPDisabled    map[string]bool             // 运行时禁用的 MCP server（页面启停）；nil=无
	Pricing        map[string]ModelPricing     // 可选；配置后 llm_usage 计价并累加会话 cost_usd
	IntentModel    string                      // 意图路由实际模型名（llm_usage 归因展示/定价键用；空=组件类型兜底）
	StepTimeout    time.Duration               // 单环节 LLM 运行上限（0=不限）；到点强制收敛为环节失败，堵「事件不断就永不回收」的无限挂起
	SessionTimeout time.Duration               // 单次编排任务的墙钟上限（0=关闭）；到点以 timed_out 终态强制收敛，把「各层有界但不封顶」的理论上限变成契约上限
	AnalyzerFirst  bool                        // A1 巡检分析器灰度门（conf patrol.analyzer_first）；false=存量全量路径
	// 身份守卫策略（spec 2026-09-15-tool-identity-otel-guard-design；conf identity_guard 平铺）：
	// 守卫开关本身在 runner 装配侧（WithGuardEnabled）；调度器只持分级策略——
	// checksum 违规是否升级整环中断（true=abort_step，false=fail_call 只拒本次调用）。
	GuardChecksumAbort bool
	// 恢复阈值（conf cluster.recover_stall / recover_dead_owner；0=包内缺省 10m/30m）。
	RecoverStall     time.Duration
	RecoverDeadOwner time.Duration
	// 自动续跑预算（P1-4，conf scheduler 平铺）：MaxAutoContinues 负=禁自动续跑、0=不限
	//（零值=存量行为）、正=上限（conf 归一后缺省 5，显式 0 由 run.go 翻译为 -1）；
	// SessionTokenBudget 会话累计 token 预算 0=不限；
	// SharedWallClock=续跑轮沿用首轮墙钟锚点（bq_session.deadline_at）；RetryQueuedOnFailure
	// =失败路径排队自动重试（缺省关，重试仍受预算约束）。
	MaxAutoContinues     int
	SessionTokenBudget   int64
	SharedWallClock      bool
	RetryQueuedOnFailure bool
	// 跨轮压缩压力阈值（批次三十六，conf scheduler.compact_threshold_tokens）：摘要+
	// 近轮结论估算 token 超过才起【历史压缩】环节做 LLM 折叠；0=缺省 2200、负=压缩面
	// 整体关闭（不折叠不存储，行为=现状）。估算口径见 tokens.go EstimateTokens。
	CompactThresholdTokens int
	// 结论合议层三开关（spec 2026-09-15-verdict-judge-design；conf verdict_judge 平铺）：
	// 编排入口按 JudgeEnabled 总门 + JudgeFlows 按流门控；JudgeMaxArtifacts 0=调用侧兜底 8。
	JudgeEnabled      bool
	JudgeFlows        map[string]bool // 键 ∈ fault_chain|pack_chain|patrol|healthcheck；true=该流启用合议
	JudgeMaxArtifacts int             // 单次合议最大裁决工件数；0=调用侧兜底 8
	// 链模板 notify 节点推送缝（spec 2026-09-18-chain-v2-workflow §6；生产=Notifier.ChainNotify）：
	// 返回 false=未配置/失败 → 节点降级留痕不阻塞链；nil=一律降级（观测有损原则）。
	ChainNotify func(chainSlug, text string) bool
	// 链内 execute 节点总闸（spec §14；conf chain.allow_execute，env BQ_CHAIN_ALLOW_EXECUTE）：
	// false（缺省）= execute 节点一律降级留痕不执行——平台不开闸，模板写了也不跑。
	ChainAllowExecute bool
	// 专家调度面（专家调度设计 2026-09-24 阶段一/二）：改派策略 conf 全局旋钮（条目/表级
	// 声明优先，未声明字段由旋钮覆盖）+ Supervisor-lite 门控与模型。
	FailoverSameDomain  *int                    // 同域改派次数全局覆盖；nil=条目/表级/代码缺省（1）
	FailoverCrossDomain *bool                   // 瞬态错误跨域兜底全局覆盖；nil=条目/表级/代码缺省（false）
	SupervisorEnabled   bool                    // Supervisor-lite 总门（conf scheduler.supervisor_enabled，缺省关）
	SupervisorModel     einomodel.BaseChatModel // 调度员决策模型（缺省复用意图面同款 chat model；nil=探针/决策静默回落存量规则）
	// 会话附件注入面（批次八十三，spec docs/COMPETENCE_UPLIFT_SPEC.md §2）：HandleTask
	// 每轮消费待注入附件（文本内联、图片/二进制报名字）。接口定义在本包——engine 不得
	// 依赖 service（架构红线），实现在 AttachmentSvc；nil=附件面未装配（tests 直构语义不变）。
	Attachments AttachmentInjector
	// 编目强制门（批次九十四，conf approval.curated_only）：true=执行类方案必须引用
	// 已装包的编目变更块（recommendation.change_ref），自由 steps 处方拒绝提审。
	CuratedOnly bool
}

// AttachmentInjector 附件按轮消费契约（scheduler 只认接口不认实现）。
type AttachmentInjector interface {
	// ConsumeForRound 取会话待消费附件并渲染注入块；渲染后即标 consumed（同批不重复注入）。
	ConsumeForRound(ctx context.Context, sessionID string) (string, error)
}

// InputAttachment 用户输入随附附件的事件元数据（payload attachments 数组元素）：
// 时间线芯片渲染与下一轮对话历史附注的共同数据源。
type InputAttachment struct {
	FileID   string `json:"file_id"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

// Scheduler 确定性编排器（混合双面之编排面——编排必须是代码）。
type Scheduler struct {
	deps  atomic.Pointer[Deps] // 平台化热替换：reload/启停后整体原子换新（Swap）
	capMu sync.Mutex           // 能力画像缓存锁（dispatch.go；TTL 30s）
	cap   *capabilityCache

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
// 返回会话终态（succeeded|failed；"" = 未接手——会话已被他路认领或已取消）。
// panic 就地转失败收敛（进程存活）：编排代码 panic 此前会杀死整个服务，
// 正是"running 会话搁浅"的产生源之一。
func (s *Scheduler) HandleTask(ctx context.Context, sess *model.Session, input string) (finalStatus string, err error) {
	defer s.recoverPanic(ctx, sess)

	// 协作式取消：注册句柄（带取消原因）。用户取消与进程停机都表现为 ctx 中止，
	// 靠 Cause 区分收敛语义（见错误尾段）。
	ctx, cancel := context.WithCancelCause(ctx)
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
	// 消费待编排输入（兼容清理旧列；真队列消费在认领迁移成功后进行，P1-1）：
	// 先清后迁——若先迁 running 再清，「迁 running→清列」窗口内接管覆写
	//（以 status='running' 为条件）会被清掉。
	_ = repo.ClearSessionPendingInput(ctx, db, sess.SessionID)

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

	// 真队列消费（P1-1）：本轮输入 = 队列全部 admitted 条目按准入序拼接（接管条目是
	// 唯一 admitted 行时自然成为本轮主语）。空则沿用认领捕获的 PendingInput（Create
	// 直写列的存量路径 / 测试直构）。条目逐条标 consumed，消费与入队两侧竞态由事务
	// 快照隔离——消费窗口内新插入的条目留给下一轮，不丢不重。
	if qtext, qerr := repo.ConsumeSessionInputs(ctx, db, sess.SessionID); qerr != nil {
		s.logf("session=%s 队列消费失败（回退 PendingInput）: %v", sess.SessionID, qerr)
	} else if strings.TrimSpace(qtext) != "" {
		input = qtext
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
	var dec Decision
	if modeDec := s.modeDecision(sess); modeDec.Target != "" {
		dec = modeDec
	} else {
		flowInput, dec = s.routeInput(ctx, db, sess, input, history, flowInput)
	}
	final, err := s.dispatchFlow(ctx, db, sess, input, flowInput, dec)
	if err != nil {
		switch {
		case context.Cause(ctx) == ErrSteered:
			// 接管：不落终态——写环节摘要后回 created，dispatcher 认领即以接管消息开新一轮
			//（与自动续跑同一管线；迁移只由本协程执行，无双跑窗口）。detached ctx：编排
			// ctx 已取消，GORM 会直接中止查询。迁移零行 = 他路已接手：不再写任何东西。
			dctx, dcancel := detachedCtx()
			defer dcancel()
			s.foldHistoryOnOverwrite(db, sess) // 接管摘要覆写 FinalReport 前折叠旧结论（批次三十六）
			return s.finalizeSteered(dctx, db, sess)
		case context.Cause(ctx) == ErrUserCancelled:
			// 用户取消：落 cancelled 终态（取消 API 已先行条件迁移，这里 0 行则尊重现终态）+ 取消报告。
			// 终态写入必须用脱离 ctx——编排 ctx 已取消，GORM 会直接中止查询，终态写不进去。
			s.foldHistoryOnOverwrite(db, sess) // 取消报告覆写 FinalReport 前折叠旧结论
			s.finalizeCancelled(db, sess, map[string]any{"error": err.Error()})
			return model.SessionCancelled, ctx.Err()
		case errors.Is(context.Cause(ctx), ErrSessionDeadline):
			// 会话级超时：timed_out 终态。必须先于「ctx.Err() != nil（进程停机）」分支——
			// 停机语义是不落终态留给恢复循环，而超时恰恰要落终态强制收敛。
			dctx, dcancel := detachedCtx()
			defer dcancel()
			return s.finalizeTimedOut(dctx, db, sess, nil)
		case ctx.Err() != nil:
			// 进程停机：不落终态、不写"失败"报告——running/waiting_approval 留给
			// RecoverInterrupted / RecoverApproved 按恢复语义收敛（恢复循环以事件静默判死）。
			return "", ctx.Err()
		}
		s.foldHistoryOnOverwrite(db, sess) // 失败说明覆写 FinalReport 前折叠旧结论（重试轮保持连续性）
		_ = repo.SetSessionFinalReport(ctx, db, sess.SessionID, "## 会话失败\n\n"+err.Error())
		// P1-2 失败路径排队语义收口：RetryQueuedOnFailure 开启且预算未尽时自动以排队
		// 输入重开一轮；缺省关=保守取向，排队明示结算（queue_abandoned 事件）不悬挂。
		if s.d().RetryQueuedOnFailure {
			if rows := s.queuedInputs(ctx, sess.SessionID); len(rows) > 0 {
				if reason, okB := s.budgetState(sess); okB {
					if ok2, _ := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionRunning, model.SessionCreated); ok2 {
						_ = repo.AddSessionAutoContinues(ctx, db, sess.SessionID, 1)
						s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
							map[string]any{"status": model.SessionFailed, "continued": true, "after_failure": true,
								"continuation_round": sess.AutoContinues + 1, "max_auto_continues": s.d().MaxAutoContinues})
						return model.SessionCreated, err
					}
				} else {
					_, _ = repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionRunning, model.SessionFailed)
					return s.finalizeBudgetExhausted(ctx, db, sess, nil, reason)
				}
			}
		}
		_, _ = repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionRunning, model.SessionFailed)
		s.abandonQueue(ctx, db, sess, repo.InputReasonSessionFailed)
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": err.Error()})
		return model.SessionFailed, err
	}
	// ===== 成功收尾段 =====
	// 接管/取消信号可能在上文检查之后、写库之前落地（窗口含多次 DB RTT）：收尾写统一
	// 走 detached ctx——编排 ctx 已取消时 GORM 直接中止查询，静默 0 行会让 DB 滞留
	// running 而下文事件谎报 succeeded（10 分钟后恢复循环再改判 failed，接管文本丢失）。
	// 终局以「受影响行数 + Cause 复查」裁决。
	dctx, dcancel := detachedCtx()
	defer dcancel()
	// 接管收尾优先于排队续跑：ErrSteered 已命中时接管消息才是下一轮主语（环节摘要作
	// 本轮报告、事件 cancelled+steered+continued），不得走下方排队续跑分支。
	if context.Cause(ctx) == ErrSteered {
		s.foldHistoryOnOverwrite(db, sess) // 接管摘要覆写 FinalReport 前折叠旧结论
		return s.finalizeSteered(dctx, db, sess)
	}
	s.foldHistoryOnOverwrite(db, sess) // 本轮报告覆写上一轮结论前折叠（批次三十六折叠主入口）
	_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID, protocol.Render(final))
	// 会话级超时先于排队续跑判定：降级路径（LLM/工具失败吃掉 ctx 错误产出降级占位报告）
	// 会把超时伪装成「成功」，这里在续跑/终态写之前复查 Cause——超时不自动续跑、不落
	// succeeded，统一走 timed_out 收敛（流程产物保留在报告中，结果存疑显性化）。
	if errors.Is(context.Cause(ctx), ErrSessionDeadline) {
		return s.finalizeTimedOut(dctx, db, sess, final)
	}
	// 编排期间有新注入（排队条目）：本轮报告落库后不落终态，回到 created 让 dispatcher
	// 认领续跑下一轮（历史经 dialogueHistory 进入下一轮 LLM 面）。仅成功路径自动续跑——
	// 失败路径按 RetryQueuedOnFailure 配置裁决（缺省关：落 failed + 排队明示结算，避免
	// 坏场景无限重跑）。接管注入若恰在本读取之前落地（接管不迁移状态，只入队 + 取消
	// 编排 ctx），同样在此命中——自然降级为「排队续跑」，与 InjectInput degraded 语义一致。
	// 续跑受 P1-4 预算闸约束：达限/禁用改落 needs_review 收敛并明示结算排队。
	if rows := s.queuedInputs(dctx, sess.SessionID); len(rows) > 0 {
		if reason, ok := s.budgetState(sess); ok {
			if ok2, _ := repo.UpdateSessionStatus(dctx, db, sess.SessionID, model.SessionRunning, model.SessionCreated); ok2 {
				_ = repo.AddSessionAutoContinues(dctx, db, sess.SessionID, 1)
				s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
					map[string]any{"status": model.SessionSucceeded, "continued": true,
						"continuation_round": sess.AutoContinues + 1, "max_auto_continues": s.d().MaxAutoContinues})
				return model.SessionCreated, nil
			}
		} else {
			return s.finalizeBudgetExhausted(dctx, db, sess, final, reason)
		}
	}
	// P3-1 目标驻留：队列空且会话绑定 active 目标 → judge 完成验证器裁决，未达成且预算
	// 未尽则注入合成续跑消息开新轮（handled=true 已自行收敛/续跑）。
	if status, handled, gerr := s.tryGoalContinuation(dctx, db, sess, ctx, protocol.Render(final), 1); handled {
		return status, gerr
	}
	// queuedInput 未命中但接管信号恰在读取之后落地（排队已清、文本已覆写 pending）：
	// 终态写前复查一次，接管收尾优先于成功收尾。
	if context.Cause(ctx) == ErrSteered {
		return s.finalizeSteered(dctx, db, sess)
	}
	// 用户取消若发生在最后一个 LLM/工具调用之后：流程会"成功"返回（如降级占位报告）——
	// 语义上已取消，不写成功报告/成功事件（降级内容会覆盖取消报告，succeeded 事件误导审计）。
	if context.Cause(ctx) == ErrUserCancelled {
		s.finalizeCancelled(db, sess, nil)
		return model.SessionCancelled, nil
	}
	finalMD := protocol.Render(final)
	_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID, finalMD)
	// SSE 真打字机：定稿报告分片节奏化下发（走编排 ctx，取消/停机即停发——余量由
	// 上面的 FinalReport 落库与 REST 报告端点兜底，绝不阻塞收尾簿记）。
	s.streamReportDeltas(ctx, sess.SessionID, sess.CaseID, finalMD)
	ok, ferr := repo.UpdateSessionStatus(dctx, db, sess.SessionID, model.SessionRunning, model.SessionSucceeded)
	if ferr != nil {
		s.logf("成功收尾终态落库失败 session=%s: %v", sess.SessionID, ferr)
	}
	if !ok {
		// 0 行：收尾窗口内状态被他路收敛（用户取消 API 先行迁移 / cluster 他副本认领）——
		// 按库内现终态补发事件，不谎报 succeeded。
		if got, gerr := repo.GetSession(dctx, db, sess.SessionID); gerr == nil {
			s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
				map[string]any{"status": got.Status, "raced": true})
			return got.Status, nil
		}
		return "", fmt.Errorf("收尾窗口内会话状态已被他路收敛且回读失败: %s", sess.SessionID)
	}
	// succeeded 已落库，接管信号仍可能恰在终态写与本检查之间落地（接管文本已挂
	// pending_input 而排队判定未命中）：迁移回 created 续跑，避免「成功 + 待消费注入」僵尸。
	if context.Cause(ctx) == ErrSteered {
		if ok, _ := repo.UpdateSessionStatus(dctx, db, sess.SessionID, model.SessionSucceeded, model.SessionCreated); ok {
			s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
				map[string]any{"status": model.SessionCancelled, "steered": true, "continued": true})
			return model.SessionCreated, nil
		}
	}
	finished := s.needsReviewOutcome(dctx, db, sess.SessionID, final)
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info", finished)
	return model.SessionSucceeded, nil
}

// routeInput 路由决策段（HandleTask 分段提取，批次二十九）：healthcheck 确定性入口 /
// 澄清与 term 衔接状态机 / 意图分类 → dec；随路写澄清挂起态、标准化反问改写、粘性
// 锚点回写、路由事件留痕与症状标准化注入。返回（注入标准化段后的）flowInput。
func (s *Scheduler) routeInput(ctx context.Context, db *gorm.DB, sess *model.Session,
	input, history, flowInput string) (string, Decision) {
	// 澄清衔接（clarify 有状态化）：上一轮消歧反问后，用户回答先按挂起的关键词做
	// 确定性分支匹配——「安全审计」「看看日志」这类回答直派对应专家，不再赌语义面
	//（此前 mock/确定性模式下此类回答直接降级自答）。未命中（用户换了话题）清掉
	// 挂起态走正常分类。@term:/@done: 前缀是标准化反问的挂起/抑制态（normalize.go，
	// 复用本列；无前缀 = 既有消歧关键词，向后兼容）。
	// A6 健康检查入口（entry=healthcheck，spec 2026-09-14-aiops-uplift-design §6）：
	// 发布后自动验证是确定性管道，不经意图路由（路由的 LLM/词表在此没有发言权）；
	// 零 findings 静默 succeeded 是降噪核心（无事不扰，异常才建会话面）。
	var dec Decision
	if sess.Entry == "healthcheck" {
		dec = Decision{Target: TargetHealthcheck, Priority: "P1", Source: "entry", Reason: "健康检查入口（确定性管道，不经路由）"}
	} else {
		pending := strings.TrimSpace(sess.PendingClarify)
		suppress := ""
		switch {
		case strings.HasPrefix(pending, termAskPrefix):
			word, origTarget, wantPlan := parseTermAsk(strings.TrimPrefix(pending, termAskPrefix))
			dec = s.classifyFor(ctx, sess, input, history)
			var entry *agents.TermEntry
			if reg := s.d().Reg; reg != nil {
				entry, _ = termEntryByWord(reg.Routing(), word)
			}
			if entry != nil {
				if refined, _, matched := resolveTermAnswer(entry, input); matched {
					annotateRefinedSlot(&dec, entry, refined)
					// 原决策点由挂起态带回：裸回答（「第一个」「CPU」）分类不出路由词，
					// 不恢复则反问反而中断了它想补齐的那个决策（故障链/方案意图）。
					// 仅在分类结果**无真实路由**（self/空）时恢复（实弹审计）：答案自带
					// 有效路由（「内存泄漏了，帮我检查」→ 巡检/内存域）时不被挂起态劫持，
					// 只保留槽位回填。
					if dec.Target == TargetSelf || dec.Target == "" {
						s.restoreTermDecisionPoint(&dec, origTarget, wantPlan)
					} else {
						demoteClarifyWinners(&dec)
					}
					pending = termDonePrefix + word // 抑制标记：同词条命中期间不二次反问
					metrics.ObserveIntentClarify("term_resolved")
				} else {
					pending = "" // 换话题：清挂起走正常分类（dec 已算）
				}
			} else {
				pending = "" // 词表已变更：放弃衔接
			}
		case strings.HasPrefix(pending, termDonePrefix):
			suppress = strings.TrimPrefix(pending, termDonePrefix)
			dec = s.classifyFor(ctx, sess, input, history)
			// 抑制态生命周期：输入仍命中被抑制词条 → 持续抑制（一次性清空会让隔轮
			// 追问陷入奇偶循环）；不再命中（换话题/表述已具体）→ 解除，恢复正常反问资格。
			// 用 KeywordHit 判命中（实弹审计）：normalizeTerms 首命中≠被抑制词——
			// 「磁盘空间不足，负载也高」首命中磁盘会提前解除负载的抑制，隔轮二次反问。
			pending = ""
			if routerkit.KeywordHit(strings.ToLower(input), suppress) {
				pending = termDonePrefix + suppress
			}
		case strings.HasPrefix(pending, targetAskPrefix):
			// 目标反问衔接（意图驱动创建，target.go）：回答按状态机消解；消解后先按回答
			// 重新分类（回答可能自带完整诉求与路由词），分类无真实路由时由挂起态恢复原
			// 决策点——裸回答（「本机」「第一个」）分类不出路由词。集群消解后 PinnedExpert
			// 已补粘，classifyFor 的 Cluster!="" 粘性分支自然接管后续轮次。答非所问=
			// 换话题：清挂起与待确认位，回落创建缺省（本机），不与用户拉扯。
			state, orig, wp := parseTargetAsk(strings.TrimPrefix(pending, targetAskPrefix))
			step := s.resolveTargetStep(ctx, db, sess, state, input, strings.ToLower(input), orig, wp)
			switch {
			case step.resolved:
				dec = s.classifyFor(ctx, sess, input, history)
				if (dec.Target == TargetSelf || dec.Target == "") && orig != "" && orig != TargetSelf && s.d().Plug.Enabled(orig) {
					demoteClarifyWinners(&dec)
					dec.Target = orig
					dec.Priority = "P1"
					dec.Source = "clarify"
					dec.Reason = "目标反问已消解（" + step.note + "），恢复原路由 " + orig
					dec.Trace = append(dec.Trace, TraceNode{Layer: "clarify", Label: "目标确认 → 恢复 " + orig,
						Hit: true, Winner: true, Detail: "被反问中断的原决策点由挂起态恢复，本轮回答仅确认目标"})
				} else {
					demoteClarifyWinners(&dec)
				}
				if wp == "1" {
					dec.WantPlan = true
				}
				pending = ""
				metrics.ObserveIntentClarify("target_resolved")
			case step.ask:
				dec = Decision{Action: "clarify", Question: step.question, Clarify: step.pending,
					Options: step.options, Target: TargetSelf, Priority: "P5", Reason: step.note, Source: "clarify"}
				pending = step.pending
			default:
				pending = ""
				if err := repo.UpdateSessionEndpoint(ctx, db, sess.SessionID, sess.Host, sess.Cluster, false); err != nil {
					s.logf("session=%s 目标待确认位清除失败: %v", sess.SessionID, err)
				}
				sess.TargetPending = false
				dec = s.classifyFor(ctx, sess, input, history)
			}
		case pending != "":
			if slug, prio, ok := s.d().Intent.ResolveClarify(pending, input); ok {
				metrics.ObserveIntentClarify("resolved")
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
			pending = ""
		default:
			dec = s.classifyFor(ctx, sess, input, history)
		}
		if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, pending); err != nil {
			s.logf("session=%s 写澄清挂起态失败: %v", sess.SessionID, err)
		}
		// 目标面（意图驱动创建，target.go）：先于标准化反问——目标是更基础的分诊维度，
		// 一次只问一件事。待确认会话走反问门（命中即改写为 clarify 决策，下一轮 @target:
		// 前缀确定性衔接）；已定目标会话走多轮迁移（文本显式点名另一目标随迁——静默
		// 错目标比反问更糟）。均须在 updatePinned 之前——反问轮不动锚点。
		lowerInput := strings.ToLower(input)
		if sess.TargetPending {
			if !s.maybeTargetClarify(ctx, db, &dec, sess, input, lowerInput) {
				// 标准化反问（输入标准化层）：词表槽位 vague 且走向决策点时把路由改写为反问
				//（下一轮 @term: 前缀确定性衔接）。
				s.maybeTermClarify(&dec, suppress, lowerInput)
			}
		} else {
			s.maybeTargetMigrate(ctx, db, &dec, sess, lowerInput, history)
			s.maybeTermClarify(&dec, suppress, lowerInput)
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

		// 症状标准化注入（输入标准化层）：归一结果作为补充段随 flowInput 全链下发
		//（扇出指令/包链模板/直派/专家 prompt 同源消费这段字符串）；原始输入保持原文。
		// 反问轮无编排，不注入。
		if dec.Action != "clarify" {
			if reg := s.d().Reg; reg != nil {
				if note := standardNote(reg.Routing(), dec.Slots); note != "" {
					flowInput += "\n\n" + note
				}
			}
			// 调度上下文结构段（阶段一·交接载荷结构化）：槽位证据/目标端点随链下发，
			// 下游专家不再只见拼接文本（专家调度设计 2026-09-24）。
			if note := dispatchContextNote(sess, dec); note != "" {
				flowInput += "\n\n" + note
			}
		}
	}
	return flowInput, dec
}

// dispatchFlow 路由分派（HandleTask 分段提取，批次二十九）：dec 决定编排流——clarify
// 反问、粘性链缺失引导、健康检查、故障链、巡检、包声明链（插拔闸门）、P5 概念类
// （websearch 或引导降级）、其余已注册目标单 agent 直派（allow 边已在路由表启动校验期保证）。
func (s *Scheduler) dispatchFlow(ctx context.Context, db *gorm.DB, sess *model.Session, input, flowInput string, dec Decision) (*protocol.Report, error) {
	switch {
	case dec.Action == "clarify": // 消歧失败：反问用户，不做臆测派发；关键词挂起到会话供下一轮确定性衔接
		metrics.ObserveIntentClarify("asked")
		// 反问轮显式观测事件（P3-5）：此前反问只有 intent_routed 的 question 字段可辨，
		// 无独立事件——补一条留痕（keyword/question 随 payload，审计与指标直读）。
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventClarifyAsked, "info", map[string]any{
			"keyword": dec.Clarify, "question": dec.Question, "target": dec.Target,
		})
		if dec.Clarify != "" {
			if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, dec.Clarify); err != nil {
				s.logf("session=%s 记录澄清挂起态失败: %v", sess.SessionID, err)
			}
		}
		// 目标确认反问（target.go）的检测对象尚未成立——如实报「待确认」，不冒认 localhost。
		symptom, summary := symptomLine(sess.Host, input), "意图消歧：需澄清后继续"
		if strings.HasPrefix(dec.Clarify, targetAskPrefix) {
			symptom, summary = "检测对象：待确认。"+input, "目标确认：需澄清后继续"
		}
		return guidanceReport(symptom, dec.Question, summary), nil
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
	case dec.Target == TargetSelf: // P5 概念类：配了检索走 websearch 调研；未配置保持引导话术降级（零环节零 LLM 调用）
		if s.d().Search != nil {
			return s.simpleAgentFlow(ctx, sess, TargetWebSearch, flowInput)
		}
		return guidanceReport("检测对象：无（概念类问题，不涉及主机）",
			"概念/操作方法类问题：未接入公开资料检索（可在 etc 配置 websearch.base_url 启用 SearXNG 调研），请描述具体主机问题（如「检查本机内存」「检查 SSH 暴力破解风险」「需要 kill 占内存进程的修复方案」）",
			"P5 自答：未接入检索，引导话术"), nil
	default:
		// 路由数据驱动：其余已注册目标一律单 agent 直派。
		return s.simpleAgentFlow(ctx, sess, dec.Target, flowInput)
	}
}

// needsReviewOutcome 成功终态的复核判定（HandleTask 分段提取，批次二十九）：
// 验证低置信与 failed 环节两支判据——链路 succeeded 但结果存疑，终态事件带
// needs_review 且持久化到会话行（通知扫描兜底读列而非重算；事件层判据两支中
// failed-steps 重算只是子集，仅命中前者的会话在丢帧后会被 sweep 漏推，实弹审计发现）。
func (s *Scheduler) needsReviewOutcome(ctx context.Context, db *gorm.DB, sessionID string, final *protocol.Report) map[string]any {
	finished := map[string]any{"status": model.SessionSucceeded}
	// 处置验证未通过：链路完成但结果存疑——标"待人工复核"。
	if final.Domain == "验证" && final.Confidence == protocol.ConfidenceLow {
		finished["needs_review"] = true
	}
	// 环节失败但链路降级走完（bottom gate 占位续行）：结果由降级内容拼合——同样置
	// needs_review 显性化（host 交互审查附带发现「step failed 会话仍标 succeeded」的
	// 收口；终态语义不引入新状态，只加复核标志）。
	if steps, serr := repo.ListStepsBySession(ctx, db, sessionID); serr == nil {
		for _, st := range steps {
			if st.Status == stepFailed {
				finished["needs_review"] = true
				break
			}
		}
	}
	if _, review := finished["needs_review"]; review {
		_ = repo.MarkSessionNeedsReview(ctx, db, sessionID)
	}
	return finished
}

// finalizeCancelled 用户取消收敛（HandleTask 错误路径/成功收尾复查/recovery 恢复段三处
// 共用，批次二十七收敛）：detached ctx 条件迁移 running→cancelled + 取消报告 + cancelled
// 事件。取消 API 已先行迁移时这里 0 行——尊重现终态，报告仍覆写为取消说明。extra 并入
// 事件载荷（error 等诊断字段）。
func (s *Scheduler) finalizeCancelled(db *gorm.DB, sess *model.Session, extra map[string]any) {
	dctx, dcancel := detachedCtx()
	defer dcancel()
	_, _ = repo.UpdateSessionStatus(dctx, db, sess.SessionID, model.SessionRunning, model.SessionCancelled)
	_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID,
		"## 会话已取消\n\n用户在编排过程中取消了会话。可注入新输入重新触发。"+s.interruptedStepsNote(dctx, db, sess.SessionID))
	// 取消即排队作废（文本仍在 user_input 事件流，下一轮历史上下文不丢）；逐条结算让
	// 队列管理面/气泡状态可溯源（P1-1）。
	_, _ = repo.SettleSessionInputs(dctx, db, sess.SessionID, repo.InputCancelled, repo.InputReasonCancelledByUser)
	payload := map[string]any{"status": model.SessionCancelled}
	for k, v := range extra {
		payload[k] = v
	}
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn", payload)
}

// finalizeSteered 接管收尾：流程产出作废为环节摘要（接管消息才是下一轮主语），迁移回
// created 续跑（与自动续跑同一管线）。供 ErrSteered 错误路径与成功收尾段复用。
func (s *Scheduler) finalizeSteered(ctx context.Context, db *gorm.DB, sess *model.Session) (string, error) {
	// P1-3：接管摘要附被中断环节清单——接管消息开新轮时，上一轮结论槽（即本报告）
	// 让 LLM 知道哪些环节半途而废。
	_ = repo.SetSessionFinalReport(ctx, db, sess.SessionID,
		steeredReport(ctx, db, sess.SessionID)+s.interruptedStepsNote(ctx, db, sess.SessionID))
	if ok, _ := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionRunning, model.SessionCreated); ok {
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
			map[string]any{"status": model.SessionCancelled, "steered": true, "continued": true})
		return model.SessionCreated, nil
	}
	// 迁移零行 = 他路已接手：不再写任何东西。
	return "", nil
}

// finalizeTimedOut 会话级超时收敛：timed_out 终态 + 超时说明报告。final 非空时保留
// 超时前已完成的降级产物（结果存疑显性化）；终态事件带 timed_out 供 FR-12/自动化链路
// 消费（notifier/automation_svc 既有分支直接复用）。等待审批亦计入时限——审批单自身
// 交给 SweepExpired 按既有 TTL 收敛。detached ctx 由调用方提供（收尾写不得依赖已死的
// 编排 ctx）。0 行 = 收尾窗口内被他路收敛（取消 API/恢复循环），按库内现终态补发事件。
func (s *Scheduler) finalizeTimedOut(ctx context.Context, db *gorm.DB, sess *model.Session, final *protocol.Report) (string, error) {
	report := "## 会话已超时\n\n会话超过会话级时限（scheduler.session_timeout），引擎强制收敛为 timed_out。可注入新输入重新触发。"
	if final != nil {
		report = protocol.Render(final) + "\n\n---\n\n> 会话超过会话级时限被强制收敛：以上为超时前已完成的环节产物，结果存疑，请人工复核。"
	}
	report += s.interruptedStepsNote(ctx, db, sess.SessionID)
	_ = repo.SetSessionFinalReport(ctx, db, sess.SessionID, report)
	// 迁移起点双状态：超时可能打在编排段（running），也可能打在等待审批段
	//（waiting_approval——session_timeout 误配为小于审批 TTL 时）；后者不迁移会搁浅到
	// 审批过期后再由恢复循环收敛。悬空的 pending 审批单无害：会话终态后无人核销 token，
	// 命令不会执行，审批单按自身 TTL 过期。
	ok, ferr := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionRunning, model.SessionTimedOut)
	if !ok && ferr == nil {
		ok, ferr = repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionWaitingApproval, model.SessionTimedOut)
	}
	if ferr != nil {
		s.logf("超时收尾终态落库失败 session=%s: %v", sess.SessionID, ferr)
	}
	if !ok {
		if got, gerr := repo.GetSession(ctx, db, sess.SessionID); gerr == nil {
			s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
				map[string]any{"status": got.Status, "raced": true})
			return got.Status, nil
		}
		return "", fmt.Errorf("超时收尾窗口内会话状态已被他路收敛且回读失败: %s", sess.SessionID)
	}
	// 超时即排队明示结算（P1-1/P1-2 同语义：不悬挂）。
	s.abandonQueue(ctx, db, sess, repo.InputReasonSessionFailed)
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
		map[string]any{"status": model.SessionTimedOut, "error": ErrSessionDeadline.Error()})
	return model.SessionTimedOut, nil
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
