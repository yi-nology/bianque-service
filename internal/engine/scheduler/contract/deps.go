// 调度器契约面（自 scheduler.go 拆出）：日志/审批闸门接口、Deps 依赖集（含热替换面
// 与各平面开关的完整注释）、附件注入契约与输入附件元数据。
package contract

import (
	"context"
	"encoding/json"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/search"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

type Logger interface {
	Errorf(format string, args ...any)
	Warnf(format string, args ...any)
}

// ApprovalGate 审批闸门抽象（service/approval_svc 实现，Phase① §5）。
type ApprovalGate interface {
	// Submit 创建审批单并注册超时撤销任务（token 在 approve 时才签发，§5.2）。
	Submit(ctx context.Context, sess *model.Session, step *model.CaseStep, plan *protocol.Report, riskLevel int, llmAssessment json.RawMessage) (approvalID string, err error)
	// AskUserSubmit 创建 ask_user 提问卡行（批次二百五十一）：与 Submit 同管道挂起，
	// request_type=ask_user 分族；决策 approved 的 note=答案文本，窗口为实现内短档。
	AskUserSubmit(ctx context.Context, sess *model.Session, stepID uint64, question string, options []string, assumption string) (approvalID string, err error)
	// AwaitDecision 阻塞等待决策（含超时置 expired）；返回终态（approved|rejected|expired）、token 与决策备注。
	AwaitDecision(ctx context.Context, approvalID string) (status, token, note string, err error)
	// ConsumeToken 一次性核销执行凭据；false = 凭据不可信，调用方必须拒绝执行。
	ConsumeToken(ctx context.Context, approvalID, token string) (bool, error)
	// MintExecToken 派发时现签执行凭据（批次九十四）：绑定 approvalID/host/单条命令
	// cmd_hash/nonce/短时效，交 ask-ops run_approved_command 逐字校验——
	// approve-what-you-execute。只传不存；一次性由 ConsumeToken（先核销后派发）
	// 与工具侧 nonce 消费共同保证。审批单须已 approved。
	MintExecToken(ctx context.Context, approvalID, host string, cmds []string) (string, error)
	// RedeemExecNonce mint 执行凭据的一次性核销（M1d 派发站闸）：派发
	// run_approved_command 前调用；false = 重放或凭据不可信（确定性拒绝派发）。
	// 表层持久（bq_exec_nonce），跨重启/跨副本有效；工具侧进程内 nonce 为第二层。
	RedeemExecNonce(ctx context.Context, host, approvalID, command, token string) (bool, error)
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
	DB     *gorm.DB
	Reg    *agents.Registry
	Guard  *dispatch.Guard
	Runner *runner.Runner
	Bus    *eventbus.Bus
	Hub    *eventbus.Hub // 按会话键控分发（SSE 单路桥接）；nil=未装配（tests 直构免配，pub 跳过）
	// Intent 意图路由面（interface 而非具体类型：路由器实现位于 intent 包，
	// intent 依赖本包的 Decision/Slots——具体类型会成环，接口面是唯一无环解）。
	Intent     IntentFace
	Gate       ApprovalGate
	PolicyGate *policy.Gate      // 操作审计门（spec 2026-09-14-policy-modes-audit-gate-design）；nil=内置缺省门（confirm 语义）
	Pool       *agentkitmcp.Pool // 真执行用（RealRun 取 shell_execute）；nil 时回退 dry-run
	Search     search.Service    // P5 概念类兜底检索（SearXNG）；nil 时概念类走单次无工具 LLM 直答（失败才降级引导话术）
	Log        Logger            // 可选；事件落库失败/panic 等引擎侧告警出口
	InstanceID string            // 副本标识（恢复扫描只回收本副本/无主会话；standalone=hostname）
	Plug       *agents.Plugboard // 专家插拔视图（平台化）；nil=全启用
	// AssetScopeFor 用户资产作用域解析缝（批次六百二十六）：入参=会话创建者，返回其
	// 有效禁用集（nil/空=全可用）。组合根注入（service/assetscope.Resolve 适配，失败
	// fail-open 为空作用域并记 WARN）；nil=未装配（测试直构语义不变）。解析只在
	// HandleTask 每轮一次，随轮次 ctx 下传（多副本天然一致，无进程内缓存）。
	AssetScopeFor func(ctx context.Context, creator string) *agents.AssetScope
	Chains        map[string]*agents.ChainDef // 包声明诊断链（平台化编排链数据化）；nil=无链
	MCPDisabled   map[string]bool             // 运行时禁用的 MCP server（页面启停）；nil=无
	Pricing       map[string]ModelPricing     // 可选；配置后 llm_usage 计价并累加会话 cost_usd
	IntentModel   string                      // 意图路由实际模型名（llm_usage 归因展示/定价键用；空=组件类型兜底）
	// ModelProbe 会话选模悬空检查（批次二百五十二，spec dialog-zcode-alignment §3）：
	// 入参档案名，返回（已装配, 回落后的缺省链模型名）。HandleTask 轮级判据：悬空=发
	// model_fallback 事件显形不炸会话。nil=未接线（测试直构），检查静默。
	ModelProbe           func(profile string) (known bool, defaultModel string)
	StepTimeout          time.Duration            // 单环节 LLM 运行上限（0=不限）；到点强制收敛为环节失败，堵「事件不断就永不回收」的无限挂起
	StepTimeoutOverrides map[string]time.Duration // 按派发目标覆盖单环节上限（批次一百八十：重链扇出 15m 不够；键=专家/链 slug，未命中走 StepTimeout）
	SessionTimeout       time.Duration            // 单次编排任务的墙钟上限（0=关闭）；到点以 timed_out 终态强制收敛，把「各层有界但不封顶」的理论上限变成契约上限
	AnalyzerFirst        bool                     // A1 巡检分析器灰度门（conf patrol.analyzer_first）；false=存量全量路径
	// GE2 迭代勘探（批次二百零八，spec §7）：iterative_explore=true 时综合环节可自判
	// 证据缺口发起受限续轮；max_explore_rounds ≤0 按缺省 2、代码钳上限 3（天花板钉死）。
	GeneralistIterativeExplore bool
	GeneralistMaxExploreRounds int
	// 身份守卫策略（spec 2026-09-15-tool-identity-otel-guard-design；conf identity_guard 平铺）：
	// 守卫开关本身在 runner 装配侧（WithGuardEnabled）；调度器只持分级策略——
	// checksum 违规是否升级整环中断（true=abort_step，false=fail_call 只拒本次调用）。
	GuardChecksumAbort bool
	// 恢复阈值（conf cluster.recover_stall / recover_dead_owner；0=包内缺省 10m/30m）。
	RecoverStall     time.Duration
	RecoverDeadOwner time.Duration
	// 启动孤儿对账宽限（批次二百八十四，conf cluster.recover_boot_grace）：进程启动即
	// 收割「本副本名下+running+最后事件早于进程启动」的孤儿会话（不等事件静默）——
	// sess-1010 发版重启「后继输入排队死锁」的根治面。0=判据 last_event < boot；正值=
	// 额外宽限（双进程重叠部署的保护垫）；负=关闭启动对账（回落纯静默路径）。
	RecoverBootGrace time.Duration
	// 轮次排水预算（批次二百九十四，conf scheduler.drain_timeout；0=缺省 60s）：
	// turn ctx 与根 ctx 取消脱钩（WithoutCancel），SIGTERM→bootstrap 关停时由
	// DrainTurns closer 等在途轮自然收敛至本预算，遗留轮强制中断留启动对账。负=
	// 整体关闭（存量语义：停机即杀轮）。部署侧 stop grace 须 ≥ 本值+启动对账余量。
	DrainTimeout time.Duration
	// ResumeInterrupted 中断自动续跑（批695，conf cluster.resume_interrupted，缺省关）：
	// running 会话在进程死亡/发版重启后不按失败收敛，而是放回 created + 注入续跑说明，
	// 让派发面认领下一轮继续（**轮级**续跑，不是字节级环节重放）；反复中断由自动续跑
	// 预算兜底。false=存量 deny-by-default。
	ResumeInterrupted bool
	// 观测面正文采集（批次五百九十三，conf otel.capture_content / content_max_chars）：
	// trace store 是永久留存面 ⇒ 缺省关；开启时各 span 出口先脱敏再截断。
	// 引擎只读这两个值（flow.ContentRules 翻译），不认配置键名。
	OTelCaptureContent  bool
	OTelContentMaxChars int
	// 实例心跳租约 TTL（批次一百三十三，conf cluster.lease_ttl；0=包内缺省 60s，负=关闭
	// 心跳判定回落纯事件静默）。打点间隔 15s（background.go instance-heartbeat，与本处
	// 耦合——调 TTL 至少留 3 拍余量）。owner=本副本/空的会话不走心跳判定，仍按事件静默
	// （hostname 稳定的副本重启后由自己收割旧孤儿，见 RecoverInterrupted 注释）。
	LeaseTTL time.Duration
	// 自动续跑预算（P1-4，conf scheduler 平铺）：MaxAutoContinues 负=禁自动续跑、0=不限
	//（零值=存量行为）、正=上限（conf 归一后缺省 5，显式 0 由 run.go 翻译为 -1）；
	// SessionTokenBudget 会话累计 token 预算 0=不限；
	// SharedWallClock=续跑轮沿用首轮墙钟锚点（bq_session.deadline_at）；RetryQueuedOnFailure
	// =失败路径排队自动重试（缺省关，重试仍受预算约束）。
	MaxAutoContinues   int
	SessionTokenBudget int64
	// TurnTokenBudget 单轮 token 预算（conf scheduler.turn_token_budget；0=不限）：
	// 单次 HandleTask 内累计 prompt+completion 达线即协作取消本轮（failed 明示原因）。
	// 与 SessionTokenBudget（只闸自动续跑）互补，防单轮多环节/重试烧穿上下文。
	TurnTokenBudget int64
	// TurnTokenBudgetByChain 按链覆盖单轮预算（conf scheduler.turn_token_budget_by_chain；
	// 键=链 slug 精确匹配；值<=0 或未命中回落 TurnTokenBudget）。覆盖只对**会话钉扎
	// 的链**生效（entry=chain 直派/绑定）；意图选链保持全局闸。
	TurnTokenBudgetByChain map[string]int64
	SharedWallClock        bool
	RetryQueuedOnFailure   bool
	// 跨轮压缩压力阈值（批次三十六，conf scheduler.compact_threshold_tokens）：摘要+
	// 近轮结论估算 token 超过才起【历史压缩】环节做 LLM 折叠；0=缺省 2200、负=压缩面
	// 整体关闭（不折叠不存储，行为=现状）。估算口径见 compact 包 tokens.go EstimateTokens。
	CompactThresholdTokens int
	// 模型可见请求存档（批次二百八十六，conf scheduler.request_snapshot，缺省关=显式
	// 开关纪律）：开启后每个 LLM 环节把实际发给模型的 system+query 全文落
	// bq_request_snapshot（会话保留修剪在写侧单点）——评测 replay 归因/诊断大脑取证/
	// 审计重建的数据源（对标 deepseek-harness「model-visible means logged」）。
	RequestSnapshot bool
	// 上下文窗口口径（批次二百八十七，conf scheduler.context_window_tokens）：请求
	// 压力计（pressure.go，dsh token-meter 对标）的窗口基线——0=缺省 128000，负=
	// 压力面整体关闭（构成条不带压力字段、高水位闸不触发，存量行为）。平台级单值：
	// 会话选模各模型窗口不同，v1 不分档（挂账随 provider 元数据化细化），按在用
	// 模型最小窗口设保守值。
	ContextWindowTokens int
	// 结论合议层三开关（spec 2026-09-15-verdict-judge-design；conf verdict_judge 平铺）：
	// 编排入口按 JudgeEnabled 总门 + JudgeFlows 按流门控；JudgeMaxArtifacts 0=调用侧兜底 8。
	JudgeEnabled      bool
	JudgeFlows        map[string]bool // 键 ∈ fault_chain|pack_chain|patrol|healthcheck；true=该流启用合议
	JudgeMaxArtifacts int             // 单次合议最大裁决工件数；0=调用侧兜底 8
	// 链模板 notify 节点推送缝（spec 2026-09-18-chain-v2-workflow §6；生产=Notifier.ChainNotify）：
	// 返回 false=未配置/失败 → 节点降级留痕不阻塞链；nil=一律降级（观测有损原则）。
	ChainNotify func(chainSlug, text string) bool
	// 凭证类型名册 provider（批次一百八十六接入引导卡；组合根从凭证注册表 List() 投影；
	// nil=引导层旁路——凭证配置构式按既有路由走）。engine 不依赖 credentials（policy 红线）。
	CredentialTypes func() []CredentialTypeMeta
	// 链内 execute 节点总闸（spec §14；conf chain.allow_execute，env BQ_CHAIN_ALLOW_EXECUTE）：
	// false（缺省）= execute 节点一律降级留痕不执行——平台不开闸，模板写了也不跑。
	ChainAllowExecute bool
	// 图模型执行预算（spec 2026-10-22 §5.6；conf chain.max_graph_nodes / chain.max_graph_depth）：
	// 0=走缺省（64 节点 / 16 层）。超限即终止并留痕。
	ChainMaxGraphNodes int
	ChainMaxGraphDepth int
	// 只读巡检工作流的执行引擎路由（迁移 M1；conf chain.wf_engine）：
	// ""/off=既有图执行器（缺省）；readonly=只读子集经 runtime Workflow（wfengine）。
	// 其余值按 off 处理并留日志。路由在链入口一次定死（同任务禁双写）。
	ChainWFEngine string
	// 只读链 wf 路径的快照存储形态（迁移 M1；conf chain.wf_store）：
	// ""/memory=进程内（缺省）；mysql=宿主主库持久快照（bq_wf_snapshot，
	// kernel StoreCAS 判据，跨重启续跑）。所有权闸仍为进程内（M1 单副本）。
	ChainWFStore string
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
	// Mentions @ 引用标记检索渲染面（M1b-2，service issue #17；nil=关闭）：
	// 轮次启动解析输入中的 [@type:name] 标记（词表闭集 skill|knowledge|file，
	// 专家=钉扎语义不走标记），按类型检索资源内容渲染注入块拼 LLM 面——
	// 路由面仍用原始输入（与附件块同纪律）。解析器单源=本包 mention.go。
	Mentions MentionResolver
	// 编目强制门（批次九十四，conf approval.curated_only）：true=执行类方案必须引用
	// 已装包的编目变更块（recommendation.change_ref），自由 steps 处方拒绝提审。
	CuratedOnly bool
	// 自主压缩交互/记忆先读（批次一百六十一，对标 ZCode 自主运行范式；conf intent.memory_hint）：
	// MemoryHint 记忆先读路由提示面总闸（缺省关，开启时启动 WARN——AGENTS.md 配置显性化纪律）；
	// MemoryHintMinSessions 经验成立下限（同主机窗口内最少几次绑定，0=缺省 2）。
	MemoryHint            bool
	MemoryHintMinSessions int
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
