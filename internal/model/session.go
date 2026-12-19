// 会话域：一次交互的生命周期载体（会话行 / 环节 / 输入 / 目标 / 分享 /
// 压缩 / 待办 / 授权额度 / 请求快照）。
package model

import (
	"encoding/json"
	"time"
)

// Session 会话（一次运维交互，含多轮输入）。表 bq_session。
// Phase① 一次会话对应一个案例：CaseID 由服务层生成（<MMDD>-<4rand>），环节/审批/事件共用。
type Session struct {
	ID        uint64 `json:"id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	CaseID    string `gorm:"index" json:"case_id,omitempty"`
	Owner     string `gorm:"size:64" json:"owner,omitempty"` // 认领副本（worker 拉起语义）
	// PendingClarify 消歧澄清挂起态（批次一百一十八 E 项结构化）：PendingState 的 JSON
	//（k=disambig|term|done|target 四态 + 词条/阶段/原路由/方案位），唯一合法形态
	//（2026-10-07 兼容清扫起：三代格式读路径退役，非 JSON 挂起值按无挂起处理）。空 = 无挂起。
	PendingClarify string `gorm:"size:256" json:"pending_clarify,omitempty"`
	// PinnedExpert 粘性锚点（专家粘性会话）：非空时后续轮次先走粘性直派路径
	//（硬规则→P0→粘性判定→出域才全量路由，spec 2026-09-13-expert-pinned-session §2）。
	// 空=未绑定（存量行为）；self/概念类落点不粘。
	PinnedExpert string `gorm:"size:64" json:"pinned_expert,omitempty"`
	// Creator 会话创建者身份（operator JWT sub / "automation:<id>" / "alerts:webhook"）；
	// 空 = 鉴权关闭期无身份。审批分离（approval.require_separate_approver）据此比对提审人
	// 与决策人，提审链路 Gate.Submit → Approval.CreatedBy 顺流而下。
	Creator string `gorm:"size:64" json:"creator,omitempty"`
	Entry   string `gorm:"size:16" json:"entry,omitempty"` // incident|patrol|query
	// Host 诊断目标主机：同主机经验路由提示面（批次一百六十一）/目标迁移等 host 维
	// 查询的取数键（索引追加四补挂，AutoMigrate 幂等建）；集群目标时留空与 Cluster 互斥。
	Host string `gorm:"index:idx_bq_session_host" json:"host,omitempty"`
	// Cluster K8s 集群诊断目标(=kubeconfig 凭证名,如 "106"):诊断目标为集群而非
	// 单机时填此列(Host 留空)——k8sgpt 面经 sidecar 凭证取数,与 SSH Host 语义互斥。
	Cluster string `gorm:"size:64" json:"cluster,omitempty"`
	// TargetPending 目标待确认（意图驱动创建）：人工路径创建时未显式给目标（host 与
	// cluster 均空）置位——首轮路由若文本也无目标信号（本机词面/IP/集群凭证名），调度器
	// 在派发前主动反问「本机/远程主机/K8s 集群」，消解后写回 host/cluster 并清位
	//（scheduler/target.go）。机器身份（告警/自动化/链）与 healthcheck/chain 入口不置位，
	// 机器编排行为不变；host 仍按创建缺省落 localhost，下游零感知。
	TargetPending bool `gorm:"default:false" json:"target_pending,omitempty"`
	// PendingQuestion/PendingOptions 目标反问待确认卡数据（批次一百三十八）：反问轮
	// 落问题文本与结构化选项（[{label,target,hint}]）供前端渲染可点选卡片；消解/逃逸轮清除
	//（question 空=无待确认）。与 PendingClarify（消歧关键词挂起态）正交不复用。
	// 4096=批次三百三十：集群选项带凭证标签提示后 512 会截断（16 凭证×标签实算越界，
	// 截断=前端 JSON.parse 失败整卡消失）；AutoMigrate 基线 v0 幂等放宽。
	PendingQuestion string `gorm:"size:256" json:"pending_question,omitempty"`
	PendingOptions  string `gorm:"size:4096" json:"pending_options,omitempty"`
	Status          string `gorm:"size:24;index" json:"status,omitempty"` // created|running|waiting_approval|succeeded|failed|cancelled|timed_out（timed_out=会话级时限强制收敛）
	CurrentStep     string `gorm:"size:64" json:"current_step,omitempty"` // 当前 agent_slug
	Title           string `json:"title,omitempty"`
	FinalReport     string `gorm:"type:text" json:"final_report,omitempty"` // 渲染后 Markdown（用户可见，禁 JSON dump）
	// FinalReportJSON 终报协议 JSON（批次一百三十七）：finalizeWithPlan 拼合产物的机器可读
	// 真身——下游自动化/工单回写/外部集成消费此列（对标 HolmesGPT 全 JSON first-class），
	// Markdown（FinalReport）仍是唯一用户可见面。写边界唯一（批次一百四十一坍缩）：
	// repo.SetSessionFinal / FinalizeSession 的 reportJSON 非 nil=协议轮双写，nil=文案轮
	//（失败/取消/超时/接管/预算收敛说明）清投影——两列同源由签名保证，禁直写本列。
	FinalReportJSON string `gorm:"type:text" json:"final_report_json,omitempty"`
	TraceID         string `json:"trace_id,omitempty"`
	// RequirementID 关联需求（M1b，spec §4.1 B5 翻转 FK：需求跨会话、会话可关联/
	// 更换/解除需求）。空=未关联。AutoMigrate 纯加列（批734 双活窗纪律）。
	RequirementID string `gorm:"size:64;index" json:"requirement_id,omitempty"`
	// ProjectID 项目空间归属（0.23 LoopForge Project 对齐 MVP）：空=未归属；
	// 删除项目只解绑（本列置空），不删会话。AutoMigrate 纯加列。
	ProjectID string `gorm:"size:32;index" json:"project_id,omitempty"`
	// ClaimToken/LeaseUntil 认领租约地基（M1d，spec §5A；AutoMigrate 纯加列）：
	// 认领时铸造 token+租约（taskboard 语义：token 由存储铸造、续期不递增），
	// LeaseUntil 零值=不限期（taskboard.LeaseHeld 同口径）。本批资格判定不动
	//（owner 语义照旧），租约列为摘门裁定预留活判据。
	ClaimToken string    `gorm:"size:64" json:"claim_token,omitempty"`
	LeaseUntil time.Time `json:"lease_until,omitempty"`
	// PolicyMode 执行策略模式（spec 2026-09-14-policy-modes-audit-gate-design）：
	// confirm（缺省，变更前确认）| auto（低风险系统代批）| plan（只审不执行）| full（L1-L3 代批）。
	// 空 = confirm。运行中可切换（批次二百五十 SetPolicyMode，下一轮生效；审批分离开启
	// 时 auto|full 切换被服务层钳拒——进行中轮按已读档跑完，无悬空审批竞态）。
	PolicyMode string `gorm:"size:16" json:"policy_mode,omitempty"`

	// PolicyVersion 会话创建时的授权策略版本（批次五百一十八，internal/policyver
	// 指纹）：回答「这个会话**凭什么**被允许跑」——PolicyMode 只答「用什么档跑」。
	// 写边界唯一：repo.CreateSession（诞生点快照；此后策略怎么变都不回写，本列的
	// 价值恰是「当时那一版」）。读方 = 诊断包策略段（按当前版本比对算落后会话数）。
	PolicyVersion string `gorm:"size:16" json:"policy_version,omitempty"`

	// NeedsReview 会话成功但结果存疑（验证低置信 / 存在 failed 环节）：通知扫描兜底读列
	// 而非重算——事件层判据的验证低置信支无法由 failed-steps 重算覆盖（实弹审计发现）。
	NeedsReview bool `gorm:"default:false;index" json:"needs_review,omitempty"`

	// Priority 派发优先级（批次一百九十三 R12）：小者先被认领（人工 20 > 通道 40 >
	// 告警 60 > webhook 80 > 自动化 100，语义映射 SessionPriorityFor 单源）；存量行
	// AutoMigrate 补列取 default 100（自动化档，不抢新会话）。
	Priority int `gorm:"not null;default:100;index" json:"priority,omitempty"`

	// Thinking 会话级思考档位（spec 2026-09-21-conversation-uplift P2-4）：
	// auto（缺省，按 strong_prefixes 前缀路由）| on（本会话环节恒走深度档）| off（恒走快档）。
	// 空 = auto。注：当前 LLM 链无 per-request extra_body 钩子，档位实现为模型链切换
	//（deep/fast 角色档），非供应商 thinking 参数直传。
	Thinking string `gorm:"size:8" json:"thinking,omitempty"`
	// ModelProfile 会话级选模档案名（批次二百五十二，spec 2026-10-09-dialog-zcode-alignment §3）：
	// 非空=本会话专家环节恒走该档案链（用户显式选择压过 thinking 档位；裁决 slug 治理件
	// 除外）；悬空（档案删除/停用/密钥摘除）回落平台角色路由并以 model_fallback 事件显形。
	// 空=平台角色路由（存量行为）。粒度=平台模型档案名而非任意模型名——端点/密钥归平台
	// 治理，用户带端点凭证挂账独立批（spec §6）。
	ModelProfile string `gorm:"size:64" json:"model_profile,omitempty"`
	// AutoContinues 自动续跑已用轮数（P1-4 续跑预算）：排队续跑与目标续跑共用同一计数，
	// 达 conf scheduler.max_auto_continues 上限后不再自动开轮，落 needs_review 收敛。
	AutoContinues int `json:"auto_continues,omitempty"`
	// ConvMode 对话模式（批次三十九，对标 ZCode runtime_mode）：auto=智能分诊（空值缺省）、
	// quick=快速咨询（跳过分诊直派问答专家）、deep=深度诊断（绑定链>绑定专家>故障链）。
	// 只改流程选择，审批闸门/执行策略不受影响。
	ConvMode string `gorm:"size:8" json:"conv_mode,omitempty"`
	// CustomInstruction 会话级自定义设定（批次二百三十五「灵魂设定」）：用户为本会话
	// 写的偏好与要求（答复侧重/口吻/禁忌），assemble 在专家 prompt 后、防线段前注入
	//（防线声明不得推翻平台纪律）。空=未设置；服务层限长（session_svc.MaxCustomInstruction）。
	CustomInstruction string `gorm:"type:text" json:"custom_instruction,omitempty"`
	// DeadlineAt 会话共享墙钟锚点（P1-4 continuation_wall_clock=shared 时使用）：首轮
	// HandleTask 写 now+session_timeout，自动续跑轮沿用该锚点判定超时；per_turn 模式不写。
	DeadlineAt *time.Time `json:"deadline_at,omitempty"`

	// LLM 用量汇总（C2 加速列：PublishUsage 收到 llm_usage 时同步累加；明细以 bq_event 事件流为准）。
	PromptTokens     int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens int64   `json:"completion_tokens,omitempty"`
	LLMCalls         int64   `json:"llm_calls,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"` // 成本估算（conf llm.pricing 计价；未配价=0）
	// CostUnpricedCalls 未配价调用计数（#29 成本 unknown 语义）：>0 说明 cost_usd 只是
	// 「已配价部分的钱」，不是全部——列表/详情必须显示「成本未知/部分未知」而不是 $0。
	// 与 llm_usage 事件的 cost_unpriced 标志同源（逐次真实调用累计）。
	CostUnpricedCalls int64 `json:"cost_unpriced_calls,omitempty"`

	CreatedAt time.Time `gorm:"index" json:"created_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`

	// OutcomeNotifiedAt FR-11/12 终态通知已处理标记（通知扫描兜底的幂等锚点）：实时
	// watcher 与周期扫描共用 notifyOutcome，判定完成（含「按设计静默」的 succeeded/
	// cancelled/手工会话）即标记——终态行该列为 NULL 即总线丢帧/进程崩溃窗口内漏推的
	// 候选。值本身不外露、不参与视图。
	OutcomeNotifiedAt *time.Time `gorm:"index" json:"-"`

	// TeamID 团队作用域（批次九十四，G2b）：非空=团队共享会话（成员+admin 可见，
	// 创作者恒可见，写操作仍限属主/admin）；空=既有归属语义。值=bq_team.slug。
	TeamID string `gorm:"size:32;index" json:"team_id,omitempty"`
	// ParentSessionID 分叉来源（批次九十八，G7）：fork 出的新会话回指原会话；
	// 空=原生会话。链锚点（bq_chain_resume）随 fork 接管——同链同输入续跑命中锚点。
	ParentSessionID string `gorm:"size:64;index" json:"parent_session_id,omitempty"`
}

// CaseStep 案例环节（状态机节点；层级编排 = ParentStepID 树）。表 bq_case_step。

type CaseStep struct {
	ID           uint64          `json:"id,omitempty"`
	CaseID       string          `json:"case_id,omitempty"`
	SessionID    string          `gorm:"index" json:"session_id,omitempty"`
	ParentStepID *uint64         `json:"parent_step_id,omitempty"` // 层级编排父环节；nil = 顶层环节
	Seq          int             `json:"seq,omitempty"`            // 环节序号
	AgentSlug    string          `json:"agent_slug,omitempty"`
	StepType     string          `gorm:"size:16" json:"step_type,omitempty"` // readonly|plan|approval|execute|verify
	Depth        int             `json:"depth,omitempty"`
	Status       string          `gorm:"size:24;index" json:"status,omitempty"`                  // statemachine 状态机枚举
	ReportJSON   json.RawMessage `gorm:"serializer:json;type:text" json:"report_json,omitempty"` // protocol.Report
	Error        string          `json:"error,omitempty"`
	StartedAt    *time.Time      `json:"started_at,omitempty"`
	FinishedAt   *time.Time      `json:"finished_at,omitempty"`
	CreatedAt    time.Time       `json:"created_at,omitempty"`
}

// Approval 审批单（唯一硬门）。表 bq_approval。

type SessionInput struct {
	ID uint64 `json:"id"`
	// SessionID+Status 复合索引：排队读取（ListAdmitted）与收尾结算（SettleAll）都是
	// WHERE session_id AND status='admitted' 热路径。
	SessionID string `gorm:"index:idx_bq_session_input_session,priority:1" json:"session_id"`
	Status    string `gorm:"size:16;index:idx_bq_session_input_session,priority:2" json:"status"` // admitted|consumed|cancelled|discarded
	// Content 注入文本（admit 时已过 maxInputLen 校验）。
	Content string `gorm:"type:text" json:"content"`
	// Author 人类发言人登录身份（LoopForge 消息作者对齐；队列提升/编辑引导发布 user_input
	// 事件时沿用原始作者，机器/匿名/旧行为空串）。
	Author string `gorm:"size:64" json:"author,omitempty"`
	// Takeover 接管注入（ErrSteered 协作中止当前轮，本条是下一轮 prompt 主语）。
	Takeover bool `json:"takeover,omitempty"`
	// Reason 结算原因（非 admitted 态时有值）：cancelled_by_user|taken_over|superseded|
	// session_failed|session_resumed|user_removed|promoted|auto_continue_disabled。
	Reason     string     `gorm:"size:32" json:"reason,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ConsumedAt *time.Time `json:"consumed_at,omitempty"`
}

func (SessionInput) TableName() string { return "bq_session_input" }

// SessionTarget 会话目标驻留（P3-1 目标驱动续跑，对标 goal-continuation）：目标挂会话，
// turn 空闲且目标 active 时经 judge 完成验证器裁决——passed 即完成收敛，否则以合成续跑
// 消息开新轮。表 bq_session_target。

type SessionTarget struct {
	ID uint64 `json:"id"`
	// SessionID+Status 复合索引：续跑判定（GetActiveTarget）与取消结算热路径。
	SessionID   string    `gorm:"index:idx_bq_session_target_session,priority:1" json:"session_id"`
	Status      string    `gorm:"size:16;index:idx_bq_session_target_session,priority:2" json:"status"` // active|completed|cancelled|paused
	Objective   string    `gorm:"type:text" json:"objective"`
	Iteration   int       `json:"iteration,omitempty"`                   // 已续跑轮次（展示与预算联动）
	NextAction  string    `gorm:"size:512" json:"next_action,omitempty"` // 验证器给出的下一步（随续跑消息下发）
	LastVerdict string    `gorm:"size:16" json:"last_verdict,omitempty"` // passed|failed|failed_closed
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (SessionTarget) TableName() string { return "bq_session_target" }

// SessionShare 会话只读分享（token 制，可撤销）：链接持有者在控制台只读打开该会话。
// 同一会话至多一条活跃分享（session_id 唯一）；撤销后可再次分享（换新 token）。

type SessionShare struct {
	Token     string     `gorm:"primaryKey;size:32" json:"token"`
	SessionID string     `gorm:"size:64;uniqueIndex:uq_share_session" json:"session_id"`
	CreatedBy string     `gorm:"size:64;column:creator" json:"created_by,omitempty"` // 列名统一批733（迁移0006），同 Approval.CreatedBy 注释
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

func (SessionShare) TableName() string { return "bq_session_share" }

// SessionCompact 跨轮结论滚动压缩（批次三十六，对标 ZCode compaction 的扁鹊简版）：
// FinalReport 是单列——新一轮成功收尾覆写时上一轮结论即丢失。本表折叠「即将被覆写的
// 旧结论」：Summary 为历史结论的 LLM 压缩摘要（压力触发才生成），Pendings 保留近几轮
// 结论原文（preserved tail）。表 bq_session_compact，一会话一行。

type SessionCompact struct {
	ID uint64 `json:"id"`
	// SessionID 唯一索引：dialogueHistory 装配与折叠覆写都是按会话单行读写。
	SessionID string `gorm:"size:64;uniqueIndex:uq_session_compact_session" json:"session_id"`
	// Summary 历史结论压缩摘要（空=尚未折叠过）。
	Summary string `gorm:"type:text" json:"summary,omitempty"`
	// Pendings 近几轮结论原文（JSON 字符串数组，旧→新；每条写入时已截断）。
	Pendings string `gorm:"type:text" json:"pendings,omitempty"`
	// FailCount 压缩摘要连续失败计数（≥CompactFailLimit 停用本会话折叠，防反复烧 LLM）。
	FailCount int       `json:"fail_count,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SessionCompact) TableName() string { return "bq_session_compact" }

// RequestSnapshot 模型可见请求存档（批次二百八十六，对标 deepseek-harness
// 「model-visible means logged」）：每个 LLM 环节装配完成、实际发给模型的
// system+query 全文（初始请求形态；后续 ReAct 迭代的工具轮次由 bq_event 的
// tool_call/tool_result/reasoning 留痕，两者合起来可精确重建本轮模型所见——
// 评测 replay 归因/诊断大脑取证/审计重建的数据源）。
// 显式开关 conf scheduler.request_snapshot（缺省关——评测/取证/审计部署开启；
// 「配置齐即激活」纪律的显式开关形态）。会话保留上限由写侧修剪
// （repo.SaveRequestSnapshot，无后台任务）；段全文入库前按 CapSnapshotSeg 截断。
// 表 bq_request_snapshot。

type SessionTodo struct {
	SessionID string `gorm:"primaryKey;size:64" json:"session_id"`
	// Todos 任务清单 JSON 数组（[{content,status}]，与 todo_plan 工具入参同形）。
	Todos     string    `gorm:"type:text" json:"todos"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SessionTodo) TableName() string { return "bq_session_todo" }

// SessionGrant 会话同类授权（批次五十一，对标 ZCode sessionRuleset 的 PG 形态）：
// 操作者在会话内批准某类方案时可授予「本会话同类不再确认」——多副本下轮次跨副本
// 漂移，授权必须落 PG 而非进程内。L4（delete 级）永不授予（alwaysAsk 语义）。

type SessionGrant struct {
	ID        uint64    `json:"id"`
	SessionID string    `gorm:"size:64;uniqueIndex:uq_session_grant,priority:1" json:"session_id"`
	GrantKey  string    `gorm:"size:64;uniqueIndex:uq_session_grant,priority:2" json:"grant_key"` // request_type
	Approver  string    `gorm:"size:64" json:"approver"`
	RiskLevel int       `json:"risk_level"`
	CreatedAt time.Time `json:"created_at"`
}

func (SessionGrant) TableName() string { return "bq_session_grant" }

// MemoryAtom 分层记忆事实卡（批次八十，对标 Octop octop-memory 的 L2 AtomCard）：
// 诊断终稿蒸馏出的稳定事实/决策，以 subject（主机/集群）为锚点供后续诊断召回注入。
// 版本链 = append-only + supersede：更正不覆写旧行，写新行并把旧行 Status 置
// superseded（SupersededBy 指向新行）；签名（subject+kind+断言规范化 sha256）唯一
// 索引做创建期去重；疑似矛盾（同 subject 同 kind 高相似但断言不同）进 needs_review
// 等人工裁决，裁决动作只改状态不再生成新行。

type RequestSnapshot struct {
	ID uint64 `json:"id"`
	// SessionID 索引：按会话取最近存档（保留修剪/回放页读路径）。
	SessionID string `gorm:"size:64;index:idx_bq_request_snapshot_session" json:"session_id"`
	CaseID    string `gorm:"size:64" json:"case_id,omitempty"`
	StepID    uint64 `json:"step_id,omitempty"`
	Agent     string `gorm:"size:128" json:"agent,omitempty"`
	// System 系统提示全文（soul/prompt/防线/技能/记忆/todo/工具缺失声明等段的最终拼装）。
	System string `gorm:"type:text" json:"system,omitempty"`
	// Query 用户侧请求全文（本轮输入+跨轮历史槽+附件注入的最终形态）。
	Query     string    `gorm:"type:text" json:"query,omitempty"`
	Chars     int       `json:"chars"` // system+query 合计 rune 数（截断前口径）
	CreatedAt time.Time `json:"created_at"`
}

func (RequestSnapshot) TableName() string { return "bq_request_snapshot" }

// User 控制台账户（spec 2026-09-21-identity-isolation-accesslog）：简易登录面。
// 仅 admin|user 两角色；匿名（anonymous）不是行——匿名身份锚在前端 client_id，
// 不落账户表。表 bq_user。
