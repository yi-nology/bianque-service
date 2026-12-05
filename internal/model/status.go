// status.go — 会话/审批状态与机器身份 creator 的单一常量源（批次二十七收敛）。
// 值即 DB 列与事件载荷的历史字面量，只增不改。环节（step）状态单一事实源在
// engine/statemachine.StepStatus（批次二十八起 scheduler 侧以 stepXxx 无类型别名消费，
// 裸字面量缺口已关）。
package model

import "slices"

import "strings"

// 会话状态（bq_session.status，见 models.go Session.Status 契约注释）。
const (
	SessionCreated         = "created"
	SessionRunning         = "running"
	SessionWaitingApproval = "waiting_approval"
	// SessionPaused 运行暂停（#28 对标 LoopForge LOOP pause/resume）：仅图/链执行在
	// **波次边界**协作让行（当前节点跑完后不再调度下一波），恢复即继续同一轮。
	// 与非链会话无关：Pause API 只对 entry=chain 放行。
	SessionPaused    = "paused"
	SessionSucceeded = "succeeded"
	SessionFailed    = "failed"
	SessionCancelled = "cancelled"
	SessionTimedOut  = "timed_out"
)

// SessionTransitions 会话状态迁移白名单（状态机显式化，2026-10-03 会话平面审计）：
// 此前 24 处条件 UPDATE 散落 service/scheduler/repo，正确性论证全在注释里——本表把
// 「谁可以到谁」收成代码不变式，repo.TransitionSessionStatus 迁移前校验，非法迁移
// 响亮报错而非静默零行。新增写路径先改本表再写代码（与 architecture-policy 同纪律）。
//
//	from="" (不限前置) 仅为恢复循环强制收敛 failed 保留——不经本表校验。
var SessionTransitions = map[string][]string{
	// created：认领编排（HandleTask）/ 未开跑即取消（Cancel API）。
	SessionCreated: {SessionRunning, SessionCancelled},
	// running：编排收尾全族（续跑回 created/终态三分/接管）+ 审批进出（plan.go 提审/
	// 恢复重入）。
	SessionRunning: {SessionCreated, SessionWaitingApproval, SessionSucceeded, SessionFailed,
		SessionCancelled, SessionTimedOut, SessionPaused},
	// paused（#28）：恢复回 running；取消/超时/中断收敛到终态；集群中断续跑回 created
	// （resume_interrupted 开关下与 running 同语义）。
	SessionPaused: {SessionRunning, SessionCreated, SessionSucceeded, SessionCancelled, SessionFailed, SessionTimedOut},
	// waiting_approval：批准恢复（recovery/plan）/ 会话取消 / 会话级超时兜底收敛 /
	// **终态收敛（succeeded/failed，批次五百四十四）**。
	//
	// 为什么补这两条边（不是「宽点白名单」，是补一条缺失的不变式）：等待审批态是
	// 审批/提问挂起的**唯一停留点**，挂起期的会话状态迁移写（进入 waiting_approval /
	// 回迁 running）一旦丢失（DB 抖动或编排 ctx 已死），会话就永久滞留在该态 ⇒ 终态
	// 写只认 running 起点 ⇒ 0 行 ⇒ **会话永不入终态**（终报已落、状态不落、事件谎报），
	// 且恢复循环对它无能为力（RecoverInterrupted 只扫 running；RecoverApproved 对
	// 「已批准且 token 已核销」的审批单按设计跳过——不自动重跑，可能已有副作用）。
	// 超时收尾早有双起点先例（waiting_approval → timed_out 就在本行），成功/失败收尾
	// 缺同款 = 同族两处一种纪律一种没有。本表是「谁可以到谁」的不变式，故在此补齐。
	SessionWaitingApproval: {SessionRunning, SessionCancelled, SessionTimedOut, SessionSucceeded, SessionFailed},
	// 终态续跑（InjectInput）：终态可携新队列输入回 created 重开一轮；succeeded→created
	// 另服务成功收尾窗口的接管兜底（finalizeTaskSuccess 尾段）。timed_out 不回
	// created——超时产出存疑须人工显性复核后再续（InjectInput 终态分支不含 timed_out）。
	SessionSucceeded: {SessionCreated},
	SessionFailed:    {SessionCreated},
	SessionCancelled: {SessionCreated},
}

// CanTransitionSession from→to 是否在白名单内。from 空 = 不限前置（仅恢复循环强收敛
// failed 的保留语义，调用方自律）。
func CanTransitionSession(from, to string) bool {
	if from == "" {
		return true
	}
	return slices.Contains(SessionTransitions[from], to)
}

// SessionTerminalStatuses 会话终态全集（成功/失败/取消/超时——行内容不再变化）。
var SessionTerminalStatuses = []string{SessionSucceeded, SessionFailed, SessionCancelled, SessionTimedOut}

// SessionReopenableStatuses 终态续跑白名单（终态剔除 timed_out：超时产出存疑，须人工
// 显性复核后走取消→续跑，见上方 SessionTransitions 注释）。
var SessionReopenableStatuses = []string{SessionSucceeded, SessionFailed, SessionCancelled}

// IsSessionTerminal 会话是否已终态（IM 轮询/取单回写/告警回调/删除准入/通知扫描等
// 「等终态」判定的单一词表——此前四元组字面量散落 7 处，新增终态必漏改）。
func IsSessionTerminal(status string) bool { return statusIn(status, SessionTerminalStatuses) }

// IsSessionReopenable 终态会话能否直接携新输入回 created 续跑（InjectInput 准入与
// repo.ReopenTerminalSession 的共享白名单）。
func IsSessionReopenable(status string) bool { return statusIn(status, SessionReopenableStatuses) }

func statusIn(status string, set []string) bool {
	return slices.Contains(set, status)
}

// 审批状态（bq_approval.status）。
const (
	ApprovalPending   = "pending"
	ApprovalApproved  = "approved"
	ApprovalRejected  = "rejected"
	ApprovalExpired   = "expired"
	ApprovalCancelled = "cancelled"
)

// RequestTypeAskUser ask_user 提问卡（批次二百五十一，spec 2026-10-09-dialog-zcode-alignment §2）：
// bq_approval 行与变更审批同管道（挂起/决策/sweep 复用），request_type 分族——决策
// approved 的 note=答案文本而非放行信号；提审人恒空（引擎自提，无自提自批面），
// 决策权=会话属主或 admin（handler ask_user 分支）。
const RequestTypeAskUser = "ask_user"

// RequestTypePlan 计划方案单（批F1）：「方案先出后批」闭环的类型语义——引擎归一
// （plan.normalizePlanRequestType）的最终缺省值，审批面 Submit 兜底与 decide execute
// 校验共用同一字面单源。
const RequestTypePlan = "plan"

// 告警行状态（bq_alert.status）：received（占坑待接待）→ creating（认领在途，会话
// 未建成）→ session_created（已接待）/ merged（风暴合并进既有会话）/ correlated
// （批次九十一关联降噪：同拓扑键窗口内挂组进既有会话）。resolveLoser 的 CAS 认领以
// received 为守卫——新增状态时 Where 条件须同步（勿绕过常量写字面量）。
const (
	AlertReceived       = "received"
	AlertCreating       = "creating"
	AlertSessionCreated = "session_created"
	AlertMerged         = "merged"
	AlertCorrelated     = "correlated"
)

// 评测运行状态（bq_eval_run.status，批次九十七）：running（逐案回放中）→
// succeeded（全部案例落终态）/ failed（写入阶段故障）/ cancelled（管理面取消，
// 在途案例跑完当前条即停）。
const (
	EvalRunRunning   = "running"
	EvalRunSucceeded = "succeeded"
	EvalRunFailed    = "failed"
	EvalRunCancelled = "cancelled"
)

// 自动化 run 状态（bq_automation_run.status）。run_pending=已登记待建会话（登记与
// 建会话间的窗口态）；created=会话已建成（唯一终态前进值）；skipped_overlap/failed_enqueue
// =本拍跳过/入队失败的落账终态。
const (
	AutomationRunPending        = "run_pending"
	AutomationRunCreated        = "created"
	AutomationRunSkippedOverlap = "skipped_overlap"
	AutomationRunFailedEnqueue  = "failed_enqueue"
)

// 自动化规则生命周期（bq_automation.status，批608 起四态；此前仅 active|completed）。词表
// 先行、Svc.SetEnabled 映射 pause/resume/restart；**运行期不自动置 failed**——现有
// failed_enqueue + takeover + 死信 + notifier 已是韧性重试面，自动置 failed 反而静默停巡检。
// paused=人工暂停（不再预约下一拍，锚点清空，可 resume 重锚）；failed=人工重启或终态留痕
// 后可 restart（restart 语义在 SetEnabled(true)）。
const (
	AutomationStatusActive    = "active"
	AutomationStatusPaused    = "paused"
	AutomationStatusCompleted = "completed"
	AutomationStatusFailed    = "failed"
)

// 自动化 run 会话终态回写词表（bq_automation_run.outcome，批608 FR-12 顺势接线；会话
// 终态推送面回写：succeeded→succeeded、needs_review→needs_review、其余→failed）。
const (
	AutomationRunOutcomeSucceeded   = "succeeded"
	AutomationRunOutcomeFailed      = "failed"
	AutomationRunOutcomeNeedsReview = "needs_review"
)

// 机器身份会话 creator 前缀（告警 webhook / 定时自动化派发）。机器身份不参与
// 审批分离钳制——其代批语义由 DecideSystem 设计承担（session_svc 钳制注释）。
const (
	CreatorAlerts     = "alerts:"
	CreatorAutomation = "automation:"
	CreatorIM         = "im:"
	CreatorWebhook    = "webhook:"
	CreatorMcp        = "mcp:"    // MCP Server 形态（批次九十六）：机器身份前缀（mcp:server）
	CreatorTicket     = "ticket:" // 工单取单源（批次一百零二）：机器身份前缀（ticket:<slug>）
	CreatorEval       = "eval:"   // 评测运行（批次九十七）：机器身份前缀（eval:run:<id>）
	CreatorOpenAI     = "openai:" // OpenAI 兼容 chat 形态（批次二百八十二）：机器身份前缀（openai:server）
	CreatorExtAPI     = "extapi:" // 外部接入面（批次四百四十九）：机器身份前缀（extapi:server）
)

// SessionGrantKeyAll 会话全放行授权的 grant_key 通配值（批次八十一，对标 Octop
// HITL allow_all 档）：本会话内任意非 L4 方案类型自动放行。L4 恒每次确认——
// GrantSessionAll 拒写 + plan.go 判定 llmRisk<4 才查通配，双重守卫。
const SessionGrantKeyAll = "*"

// IsMachineCreator 机器身份会话（alerts:webhook / automation:<id> / im 通道 /
// webhook:<事件源> / ticket:<取单源> / openai:chat 形态，批次八十四事件源平面+
// 批次一百零二工单取单+批次二百八十二 OpenAI 兼容形态）。
func IsMachineCreator(creator string) bool {
	return strings.HasPrefix(creator, CreatorAlerts) || strings.HasPrefix(creator, CreatorAutomation) ||
		strings.HasPrefix(creator, CreatorIM) || strings.HasPrefix(creator, CreatorWebhook) ||
		strings.HasPrefix(creator, CreatorTicket) || strings.HasPrefix(creator, CreatorOpenAI) ||
		strings.HasPrefix(creator, CreatorExtAPI)
}

// 会话派发优先级（批次一百九十三 R12）：数值小者先被 dispatcher 认领——告警风暴
// 不挤掉人工交互、人工交互不排在巡检队列后面。映射按 creator 前缀（与
// IsMachineCreator 同文件单源），人为语义拍板记录：
// 人工交互(20) > IM/工单通道(40) > 告警(60) > 通用 webhook(80) > 自动化/评测(100)。
const (
	SessionPriorityHuman      = 20
	SessionPriorityChannel    = 40
	SessionPriorityAlert      = 60
	SessionPriorityWebhook    = 80
	SessionPriorityAutomation = 100
)

// SessionPriorityFor creator → 派发优先级（空/非机器前缀=人工交互档）。
func SessionPriorityFor(creator string) int {
	switch {
	case strings.HasPrefix(creator, "eval:"): // 评测回放（IsMachineCreator 名单外，非真人交互）
		return SessionPriorityAutomation
	case creator == "" || !IsMachineCreator(creator):
		return SessionPriorityHuman
	case strings.HasPrefix(creator, CreatorIM), strings.HasPrefix(creator, CreatorTicket):
		return SessionPriorityChannel
	case strings.HasPrefix(creator, CreatorOpenAI), strings.HasPrefix(creator, CreatorExtAPI):
		// OpenAI chat 形态（批次二百八十二）/ 外部接入面（批次四百四十九）：同步客户端
		// 等回复，按人工交互档抢派——机器身份（免反问/免配额）与交互优先级正交
		// （IsMachineCreator 语义≠降优先级）。
		return SessionPriorityHuman
	case strings.HasPrefix(creator, CreatorAlerts):
		return SessionPriorityAlert
	case strings.HasPrefix(creator, CreatorWebhook):
		return SessionPriorityWebhook
	default: // automation: 等其余机器身份
		return SessionPriorityAutomation
	}
}

// 记忆事实卡状态（bq_memory_atom.status，批次八十）：active 参与召回；needs_review
// 疑似矛盾待人工裁决；superseded 已被更正（版本链中间态，保留溯源）；deprecated
// 人工作废（含 needs_review 驳回）。
const (
	MemoryAtomActive      = "active"
	MemoryAtomNeedsReview = "needs_review"
	MemoryAtomSuperseded  = "superseded"
	MemoryAtomDeprecated  = "deprecated"
)

// 记忆事实卡锚点类型（bq_memory_atom.subject_kind）：global（空 subject，参与一切
// 召回）供跨主体平台级事实；host/cluster 与会话目标二态对齐。
const (
	MemorySubjectHost    = "host"
	MemorySubjectCluster = "cluster"
	MemorySubjectGlobal  = "global"
)

// 记忆事实卡类别（bq_memory_atom.kind，批次八十）：fact 稳定事实（该对象一贯如此）；
// decision 已执行过的决策；preference 偏好与约定。
//
// 注意：这一维是**宿主概念**，agent-memory 内核的 types.AtomCard 里没有它——
// 内核不认识宿主领域概念。适配层（internal/memstore）在读回时保留它，写入内核
// 产出的新卡时记 fact。
const (
	MemoryAtomKindFact = "fact"
)
