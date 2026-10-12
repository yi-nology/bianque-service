// Package model 定义 bianque 四张核心表（规范语义见 PHASE1_PLAN.md §6）。
// 约定：JSON 列一律 json.RawMessage + serializer:json + type:text——双方言（SQLite/PostgreSQL）同构；
// 时间比较在应用层做，不使用数据库时间函数（§6.0）。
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
	// PolicyMode 执行策略模式（spec 2026-09-14-policy-modes-audit-gate-design）：
	// confirm（缺省，变更前确认）| auto（低风险系统代批）| plan（只审不执行）| full（L1-L3 代批）。
	// 空 = confirm。运行中可切换（批次二百五十 SetPolicyMode，下一轮生效；审批分离开启
	// 时 auto|full 切换被服务层钳拒——进行中轮按已读档跑完，无悬空审批竞态）。
	PolicyMode string `gorm:"size:16" json:"policy_mode,omitempty"`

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
type Approval struct {
	ID                uint64          `json:"id,omitempty"`
	ApprovalID        string          `json:"approval_id,omitempty"`
	CaseID            string          `gorm:"index:idx_bq_approval_case_plan,priority:1" json:"case_id,omitempty"`
	SessionID         string          `gorm:"index" json:"session_id,omitempty"`
	StepID            uint64          `json:"step_id,omitempty"`
	PlanReport        json.RawMessage `gorm:"serializer:json;type:text;not null" json:"plan_report,omitempty"`                        // 方案报告快照
	PlanHash          string          `gorm:"size:64;not null;index:idx_bq_approval_case_plan,priority:2" json:"plan_hash,omitempty"` // sha256(plan_report)，防原样重提
	RequestType       string          `gorm:"size:32;not null" json:"request_type,omitempty"`                                         // kill|restart|package_install|fsck|delete|upgrade...
	RiskLevel         int             `gorm:"not null" json:"risk_level,omitempty"`                                                   // 1-4 终值（LLM 评估只升不降）
	LLMRiskAssessment json.RawMessage `json:"llm_risk_assessment,omitempty"`
	Status            string          `gorm:"size:16;index:idx_bq_approval_status_expires" json:"status,omitempty"` // pending|approved|rejected|expired|cancelled
	DecideTokenHash   string          `gorm:"size:64" json:"decide_token_hash,omitempty"`                           // sha256(token)；token 明文只在批准响应与引擎内存中
	L4FirstAt         *time.Time      `json:"l4_first_at,omitempty"`                                                // L4 双确认：首次批准时间（第二次批准才签发 token）
	TokenUsedAt       *time.Time      `json:"token_used_at,omitempty"`
	DecidedBy         string          `json:"decided_by,omitempty"`
	// CreatedBy 提审人（会话 Creator 顺流而下；审批分离开启时决策人不得与之相同——
	// reject 恒允许，deny 方向不受分离约束）。空 = 创建期无身份（鉴权关闭），分离不生效。
	CreatedBy    string     `gorm:"size:64" json:"created_by,omitempty"`
	DecisionNote string     `json:"decision_note,omitempty"`
	ExpiresAt    time.Time  `json:"expires_at,omitempty"`
	DecidedAt    *time.Time `json:"decided_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at,omitempty"`
}

// Event 事件审计（append-only，禁止 UPDATE；SSE 与审计共同事件源）。表 bq_event。
type Event struct {
	ID uint64 `json:"id,omitempty"`
	// SessionID+Type 复合索引：时间线/多轮历史热路径（ListEventsByType WHERE session_id AND type），
	// 事件表随会话数线性增长后避免全表扫。
	SessionID string  `gorm:"index:idx_bq_event_session_type,priority:1" json:"session_id,omitempty"`
	CaseID    string  `json:"case_id,omitempty"`
	StepID    *uint64 `json:"step_id,omitempty"`
	Type      string  `gorm:"size:32;index;index:idx_bq_event_session_type,priority:2" json:"type,omitempty"` // session_created|intent_routed|dispatch_denied|...
	Level     string  `json:"level,omitempty"`
	// NotifiedAt 事件级推送标记（identity-watch 兜底扫幂等锚点）：违规 IM 推送后落时间，
	// NULL = 未推送。当前仅 tool_identity_violation 使用；值不外露、不进时间线视图。
	NotifiedAt *time.Time      `gorm:"index" json:"-"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	CreatedAt  time.Time       `json:"created_at,omitempty"`
}

func (Session) TableName() string  { return "bq_session" }
func (CaseStep) TableName() string { return "bq_case_step" }
func (Approval) TableName() string { return "bq_approval" }
func (Event) TableName() string    { return "bq_event" }

// ExpertToggle 专家插拔开关（平台化：文件管定义、DB 管状态——spec §4）。表 bq_expert_toggle。
// 包卸载后的残留行由 reload 漂移清理删除；重装同名包 = 重置为启用。
type ExpertToggle struct {
	Slug      string    `gorm:"primaryKey;size:128" json:"slug"`
	Disabled  bool      `json:"disabled"`
	UpdatedBy string    `gorm:"size:64" json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	// SkillsOverride 技能挂摘覆盖（页面运行时组合；spec 技能解耦）：nil=未覆盖（用文件基座）；
	// JSON 字符串数组=覆盖集（空数组=显式清空该专家技能）。约定：JSON 列 serializer:json + type:text。
	SkillsOverride json.RawMessage `gorm:"serializer:json;type:text" json:"skills_override,omitempty"`
}

func (ExpertToggle) TableName() string { return "bq_expert_toggle" }

// McpToggle MCP server 运行时治理覆盖（页面管理；批次一百八十七起承载三轴：
// 运行时禁用（与配置层 enabled 两态取与，语义不变）/ 包声明 server 激活位（仅
// FromPack 条目有意义——conf 原生条目激活仍归 conf）/ 凭证绑定覆盖（JSON []string
// 引用面，空=跟随定义））。表 bq_mcp_toggle。运行时禁用=派发时工具不可见（agent
// 会话内如实降级告知），Pool 进程不杀（零流量闲置，agentkit 无断连 API）——池热换面
// 同此先例（run.go govApply：旧池不 Close，闲置回收兜底）。
type McpToggle struct {
	Server        string    `gorm:"primaryKey;size:128" json:"server"`
	Disabled      bool      `json:"disabled"`
	PackActivated bool      `json:"pack_activated"`                           // 包声明 server 激活位（conf 原生条目忽略）
	CredsOverride string    `gorm:"size:512" json:"creds_override,omitempty"` // JSON []string；空=跟随定义
	UpdatedBy     string    `gorm:"size:64" json:"updated_by,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (McpToggle) TableName() string { return "bq_mcp_toggle" }

// Plugin 插件（领域包）运行时登记（批次五十三市场运行时，docs/PLUGIN_CONTAINER_SPEC.md
// §2.4）。表 bq_plugin。「文件管定义、DB 管状态」的包级延伸：目录在 experts/ 是定义，
// 这张表是包的运行时身份（来源/版本/指纹/包级启停）。core 包 boot 播种（幂等）；
// market 包由安装流登记。包级禁用 = 加载期跳过整包（专家/技能/链/声明 server 一并消失）。
type Plugin struct {
	Name        string    `gorm:"primaryKey;size:128" json:"name"`  // 包名（pack.yaml name）
	Source      string    `gorm:"size:16" json:"source"`            // core|market（agents.PackSource*）
	Origin      string    `gorm:"size:128" json:"origin,omitempty"` // 市场来源（provenance base_url 域名）
	Version     string    `gorm:"size:64" json:"version,omitempty"` // pack.yaml version
	APIVersion  int       `json:"api_version"`
	Fingerprint string    `gorm:"size:64" json:"fingerprint,omitempty"` // pack.yaml sha256 hex
	Disabled    bool      `json:"disabled"`                             // 包级禁用（core 恒 false，写路径拒绝）
	UpdatedBy   string    `gorm:"size:64" json:"updated_by,omitempty"`
	InstalledAt time.Time `json:"installed_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (Plugin) TableName() string { return "bq_plugin" }

// Credential 凭证实例（凭证平面）：payload AES-256-GCM 加密落库，Masked 为掩码视图 JSON，
// API 永不回传明文（spec 2026-09-11-credential-plane-design §6）。
type Credential struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	Name       string `gorm:"size:64;uniqueIndex" json:"name"` // 实例名（=SSH 别名，spec §6.5）
	Type       string `gorm:"size:32;index" json:"type"`       // ssh / kubeconfig / ...
	PayloadEnc string `gorm:"type:text" json:"-"`              // base64(nonce||ct||tag)，任何响应不序列化
	Masked     string `gorm:"type:text" json:"masked"`         // 掩码视图 JSON（写入时随算随存）
	Labels     string `gorm:"size:512" json:"labels"`          // JSON []string，v1 仅展示
	// Scope 作用域三档（批次九十四，G2b；对齐 CubePlex）：global（缺省，现状全见）|
	// team（TeamID 成员+admin 可见）| user（Creator 本人+admin 可见）。使用面闸
	// （批次二百四十一）：http_query 按会话归属校验（CredentialUsageAllowed 单源，
	// global 恒放行=存量零感知）；staging 进程级装配无身份维度仍不设闸（静态引用面
	// 由入口资产的团队守卫间接约束）。
	Scope          string     `gorm:"size:8;default:global" json:"scope,omitempty"`
	TeamID         string     `gorm:"size:32;index" json:"team_id,omitempty"`
	Creator        string     `gorm:"size:64" json:"creator,omitempty"`
	Enabled        bool       `json:"enabled"`
	LastTestAt     *time.Time `json:"last_test_at"`
	LastTestOK     *bool      `json:"last_test_ok"`
	LastTestReason string     `gorm:"size:512" json:"last_test_reason"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (Credential) TableName() string { return "bq_credential" }

// 凭证作用域三档（批次九十四，G2b；对齐 CubePlex org/workspace/user 作用域）。
const (
	CredentialScopeGlobal = "global" // 缺省：现状全见（存量行空串同义）
	CredentialScopeTeam   = "team"   // TeamID 成员+admin 可见
	CredentialScopeUser   = "user"   // Creator 本人+admin 可见
)

// EvalSet 评测案例集（批次九十七，G5；golden 评测在线化）：cases_json 自包含
// （[{id,entry,host,input,expect_routes[]}]，与 scripts/eval-golden/cases.tsv 同信息面）。
// 表 bq_eval_set。
type EvalSet struct {
	ID        uint64 `json:"id"`
	Name      string `gorm:"size:64;uniqueIndex" json:"name"`
	CasesJSON string `gorm:"type:text" json:"-"`
	CaseCount int    `json:"case_count"`
	// TeamID 团队作用域（批次一百一十六）：空=全局；非空=团队案例集（异队不可见）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedBy string    `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (EvalSet) TableName() string { return "bq_eval_set" }

// EvalRun 评测运行（一批案例顺序回放；真实 LLM 消耗额度——admin 面）。
// 表 bq_eval_run。
type EvalRun struct {
	ID        uint64    `json:"id"`
	SetID     uint64    `gorm:"index" json:"set_id"`
	SetName   string    `gorm:"size:64" json:"set_name"`
	Status    string    `gorm:"size:16;index" json:"status"` // running|succeeded|failed|cancelled
	Total     int       `json:"total"`
	Done      int       `json:"done"`
	RouteHits int       `json:"route_hits"` // 路由维度自动判分命中数（宽口径=期望 slug 命中任一步骤）
	Note      string    `gorm:"size:255" json:"note,omitempty"`
	CreatedBy string    `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (EvalRun) TableName() string { return "bq_eval_run" }

// EvalCaseResult 单案例结果（路由=期望 slug 命中任一步骤/粘性专家；成本取会话列）。
// 表 bq_eval_case。
type EvalCaseResult struct {
	ID               uint64    `json:"id"`
	RunID            uint64    `gorm:"index:idx_bq_eval_case_run,priority:1" json:"run_id"`
	CaseID           string    `gorm:"size:64;index:idx_bq_eval_case_run,priority:2" json:"case_id"`
	Entry            string    `gorm:"size:16" json:"entry,omitempty"`
	Host             string    `gorm:"size:255" json:"host,omitempty"`
	Input            string    `gorm:"size:255" json:"input,omitempty"` // 截 200 落库（全文在案例集）
	ExpectRoutes     string    `gorm:"type:text" json:"expect_routes,omitempty"`
	SessionID        string    `gorm:"size:64;index" json:"session_id,omitempty"`
	Status           string    `gorm:"size:24" json:"status,omitempty"` // 会话终态
	RouteHit         bool      `json:"route_hit"`
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	LLMCalls         int64     `json:"llm_calls"`
	CostUSD          float64   `json:"cost_usd"`
	Error            string    `gorm:"size:255" json:"error,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (EvalCaseResult) TableName() string { return "bq_eval_case" }

// TicketSource 工单取单源（批次一百零二，G8 双向取单）：定时搜索 Jira 新工单 →
// 建诊断会话 → 结论评论回写工单（闭环）。表 bq_ticket_source。
type TicketSource struct {
	ID              uint64 `json:"id"`
	Slug            string `gorm:"size:64;uniqueIndex" json:"slug"`
	CredentialRef   string `gorm:"size:64" json:"credential_ref"`    // jira 类型凭证实例名
	JQL             string `gorm:"size:512" json:"jql,omitempty"`    // 叠加过滤（与内置 created 过滤 AND）
	Entry           string `gorm:"size:16" json:"entry,omitempty"`   // 取单会话入口（缺省 query）
	Project         string `gorm:"size:32" json:"project,omitempty"` // 自动开单项目键（可选）
	PollIntervalSec int    `json:"poll_interval_sec"`                // 缺省 300
	Enabled         bool   `json:"enabled"`                          // 缺省 true 由服务层给（gorm default:true 会吞零值 false）
	// TeamID 团队作用域（批次一百零四，入口平面团队化）：语义同 ImChannel——空=
	// 全局仅 admin 管理；非空=成员可管理本队源，取单产出会话随入口落团（成员只读）。
	TeamID     string     `gorm:"size:32;index" json:"team_id,omitempty"`
	LastPollAt *time.Time `json:"last_poll_at,omitempty"`
	CreatedBy  string     `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (TicketSource) TableName() string { return "bq_ticket_source" }

// TicketLink 取单链路（issue → 会话 → 结论回写状态）。表 bq_ticket_link。
type TicketLink struct {
	ID         uint64    `json:"id"`
	SourceSlug string    `gorm:"size:64;uniqueIndex:uq_ticket_link,priority:1" json:"source_slug"`
	IssueKey   string    `gorm:"size:64;uniqueIndex:uq_ticket_link,priority:2" json:"issue_key"`
	SessionID  string    `gorm:"size:64;index" json:"session_id,omitempty"`
	Status     string    `gorm:"size:24;index" json:"status"` // running|commented|failed
	Error      string    `gorm:"size:255" json:"error,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (TicketLink) TableName() string { return "bq_ticket_link" }

// Automation 定时自动化规则（spec 2026-09-11-automation）：到点动作=创建会话，
// 编排/审批/报告全链复用；调度经 ekit timertask 链式续约（任务 ID auto:<id>:<fire_ts>）。
// 表 bq_automation。
type Automation struct {
	ID          string     `gorm:"size:32;primaryKey" json:"id"`
	Title       string     `gorm:"size:128" json:"title"` // 人读名（保留用户排期原话）
	Enabled     bool       `json:"enabled"`
	TriggerType string     `gorm:"size:8" json:"trigger_type"` // cron | run_at
	CronExpr    string     `gorm:"size:64" json:"cron_expr"`   // trigger_type=cron：ekit cron.Parse（5 字段或 @every/@daily 简语）
	RunAt       *time.Time `json:"run_at"`                     // trigger_type=run_at：一次性触发时刻
	Entry       string     `gorm:"size:16" json:"entry"`       // incident|patrol|query（同会话白名单）
	Input       string     `gorm:"type:text" json:"input"`     // 到点会话输入（≤8000，同 maxInputLen）
	Host        string     `json:"host"`                       // 空=localhost（同 Create 规则）
	// Cluster K8s 集群目标（=kubeconfig 凭证名）：到点会话以集群面诊断（k8sgpt）；非空时
	// host 置空（二态互斥）。Create/Update 校验须为启用中的凭证（到点才炸→创建时就明说）。
	Cluster       string     `gorm:"size:64" json:"cluster"`
	ExpertSlug    string     `gorm:"size:64" json:"expert_slug"`   // 绑定执行专家；空=按 entry 自动路由（存量不变）
	OverlapPolicy string     `gorm:"size:8" json:"overlap_policy"` // skip（默认）| parallel
	MaxRuns       int        `json:"max_runs"`                     // 0=无限
	RunCount      int        `json:"run_count"`                    // 已实跑次数（不含 skipped）
	Status        string     `gorm:"size:16;index" json:"status"`  // active | completed（一次性已触发 / max_runs 达到）
	NextRunAt     *time.Time `json:"next_run_at"`                  // 冗余下次触发锚点（列表展示 + 扫描兜底判据）
	LastRunAt     *time.Time `json:"last_run_at"`
	LastSessionID string     `gorm:"size:64" json:"last_session_id"`
	PolicyMode    string     `gorm:"size:16" json:"policy_mode"` // 到点会话的执行策略模式（同 Session.PolicyMode）；空=confirm
	// TeamID 团队作用域（批次一百零六，入口平面团队化延伸）：语义同 ImChannel/TicketSource
	//——空=全局仅 admin 管理；非空=成员可管理本队规则（巡检 cron 属此平面），到点产出
	// 会话随入口落团（成员只读可见）。只在创建/覆盖时设置（同 host 只覆盖不清空 MVP）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedBy string    `gorm:"size:64" json:"created_by"` // JWT sub
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Automation) TableName() string { return "bq_automation" }

// AutomationRun 自动化运行历史：(AutomationID, FireTS) 唯一约束是运行幂等键——
// 定时任务/扫描兜底/多副本并发触发同一拍时，唯一约束裁定唯一 winner（spec §4.4）。
// 表 bq_automation_run。
type AutomationRun struct {
	ID           uint64    `gorm:"primaryKey" json:"id"`
	AutomationID string    `gorm:"size:32;uniqueIndex:uq_auto_fire" json:"automation_id"`
	FireTS       int64     `gorm:"uniqueIndex:uq_auto_fire" json:"fire_ts"` // 预约触发锚点（Unix 秒，非实际时刻）
	Status       string    `gorm:"size:24;index" json:"status"`             // created | skipped_overlap | failed_enqueue
	SessionID    string    `gorm:"size:64;index" json:"session_id"`
	Error        string    `gorm:"size:512" json:"error,omitempty"` // failed_enqueue 时的最后一次失败原因
	CreatedAt    time.Time `json:"created_at"`
}

func (AutomationRun) TableName() string { return "bq_automation_run" }

// Alert 外部告警接入记录（A2 告警驱动面，spec 2026-09-14-aiops-uplift-design §2）：
// fingerprint+starts_at 联合幂等锚点（照 AutomationRun 唯一约束防双跑先例）——先落
// received 行占坑再建会话，唯一索引裁定并发唯一 winner（防重投双开会话）；
// status: received →（creating 认领过渡）→ session_created / merged → resolved。
// 表 bq_alert。
type Alert struct {
	ID          uint64 `gorm:"primaryKey" json:"id"`
	Source      string `gorm:"size:64;index" json:"source"` // alertmanager|nightingale|zabbix|…
	Fingerprint string `gorm:"size:256;uniqueIndex:uq_alert_fp" json:"fingerprint"`
	StartsAt    string `gorm:"size:40;uniqueIndex:uq_alert_fp" json:"starts_at"` // RFC3339（空=服务端补当前）
	Severity    string `gorm:"size:16" json:"severity"`                          // critical|warning|info
	Host        string `gorm:"size:64;index" json:"host"`                        // labels.host 槽位（风暴合并同档分桶锚）
	Title       string `gorm:"size:512" json:"title"`
	Labels      string `gorm:"type:text" json:"labels"`      // JSON（logredact 后落库）
	Annotations string `gorm:"type:text" json:"annotations"` // JSON（logredact 后落库）
	SessionID   string `gorm:"size:64;index" json:"session_id"`
	Status      string `gorm:"size:24;index" json:"status"`
	// CallbackURL 告警源回推地址（轻量回写 C1）：webhook 入站携带、会话终态回推处理结果
	// JSON（有损不阻塞；失败仅审计留痕）。
	CallbackURL string     `gorm:"size:512" json:"callback_url,omitempty"`
	NotifiedAt  *time.Time `json:"notified_at,omitempty"` // 出站回写已完成标记（回推成功落时刻）
	// CorrelationKey 关联组拓扑键（批次九十一告警关联降噪）：host 优先、回落
	// labels.cluster（字符集守卫同 host）。同键窗口内首条建会话、余者挂组注入既有会话；
	// 空=不参与关联（键不可提取或特性关）。
	CorrelationKey string    `gorm:"size:128;index" json:"correlation_key,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

func (Alert) TableName() string { return "bq_alert" }

// ChainTemplate 控制台自定义诊断链（spec 2026-09-18-chain-v2-workflow §5）：Spec 是
// agents.ChainDef 的 JSON 形态；Enabled 即运行真值（启动装配与 reload 以 DB 为准，
// 与专家 toggle 同纪律）。删除仅限停用态、有 automation 绑定拒绝（服务层裁决）。
type ChainTemplate struct {
	ID          string `gorm:"size:32;primaryKey" json:"id"`
	Slug        string `gorm:"size:128;uniqueIndex" json:"slug"` // ^workflow/custom/[a-z0-9-]+$
	Name        string `gorm:"size:128" json:"name"`
	Description string `gorm:"size:512" json:"description"`
	Spec        []byte `gorm:"type:text" json:"spec"` // agents.ChainDef JSON
	Enabled     bool   `json:"enabled"`
	// TeamID 团队作用域（批次一百一十六，拍板点落定「按资产」）：空=全局（admin 建，
	// 全员可用）；非空=团队自有链（建团者/owner/成员建，异队不可见不可用）。包声明链
	// （packChains）不落本表不受影响——团队化只覆盖用户创建的自定义链。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedBy string    `gorm:"size:64" json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (ChainTemplate) TableName() string { return "bq_chain_template" }

// Setting 运行时可变配置 KV（settings 页，spec 2026-09-20-console-settings-page）：
// value 按键自解释——`llm.overrides` 存 LLM 文件配置的覆盖 JSON；`llm.api_key` 存
// 主密钥密封后的 API Key（credentials.MasterKey.Seal 密文，不落明文）。
type Setting struct {
	Key       string    `gorm:"primaryKey;size:64" json:"key"`
	Value     string    `gorm:"type:text" json:"value,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

func (Setting) TableName() string { return "bq_setting" }

// SessionInput 排队输入（真队列化，spec 2026-09-21-conversation-uplift P1-1）：取代
// pending_input 单列 `\n` 拼接的伪队列——逐条准入/逐条状态，事件流与队列管理面可溯源。
// 表 bq_session_input。消费模型：认领时取全部 admitted 拼接为一轮输入（保多专家编排的
// 成本模型），逐条标 consumed 回填轮次。
type SessionInput struct {
	ID uint64 `json:"id"`
	// SessionID+Status 复合索引：排队读取（ListAdmitted）与收尾结算（SettleAll）都是
	// WHERE session_id AND status='admitted' 热路径。
	SessionID string `gorm:"index:idx_bq_session_input_session,priority:1" json:"session_id"`
	Status    string `gorm:"size:16;index:idx_bq_session_input_session,priority:2" json:"status"` // admitted|consumed|cancelled|discarded
	// Content 注入文本（admit 时已过 maxInputLen 校验）。
	Content string `gorm:"type:text" json:"content"`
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
	CreatedBy string     `gorm:"size:64" json:"created_by,omitempty"`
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
//（repo.SaveRequestSnapshot，无后台任务）；段全文入库前按 CapSnapshotSeg 截断。
// 表 bq_request_snapshot。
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
type User struct {
	ID uint64 `json:"id"`
	// Username 登录名兼会话归属键（Session.Creator 直接存用户名；唯一索引防重号）。
	Username string `gorm:"size:64;uniqueIndex" json:"username"`
	PwdHash  string `gorm:"size:128" json:"-"` // bcrypt（不外发）
	// Role admin（全可见+管理面）| user（仅自己会话）。旧 JWT 无 role claim 按 admin 降级。
	Role string `gorm:"size:16" json:"role,omitempty"`
	// OidcSub OIDC 身份绑定（批次九十二）：IdP 的 sub claim；NULL=本地口令账号
	//（uniqueIndex 下多账号空值须 NULL 而非空串——'' 会撞唯一索引）。
	OidcSub     *string    `gorm:"size:128;uniqueIndex" json:"-"`
	DisabledAt  *time.Time `json:"disabled_at,omitempty"`
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

func (User) TableName() string { return "bq_user" }

// Team 团队（批次九十四，G2b；对齐 CubePlex org/workspace 最小面）：admin 建、成员制。
// 资源（会话/凭证）team 侧引用键=slug（改名不改 slug）；team 非空资源仅成员+admin 可见，
// 空=既有全局语义（向后兼容，匿名/存量形态零漂移）。表 bq_team。
type Team struct {
	ID        uint64 `json:"id"`
	Slug      string `gorm:"size:32;uniqueIndex" json:"slug"` // ^[a-z0-9][a-z0-9-]{1,31}$
	Name      string `gorm:"size:64" json:"name"`
	CreatedBy string `gorm:"size:64" json:"created_by,omitempty"`
	// Instruction 团队人设（批次二百四十三）：团队级默认设定，注入该队会话每个 LLM
	// 环节（会话级 custom_instruction 优先覆盖；同一通道无独立段）。AutoMigrate 幂等补列。
	Instruction string    `gorm:"type:text" json:"instruction,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

func (Team) TableName() string { return "bq_team" }

// TeamMember 成员关系（username 引用 bq_user；删用户不级联——成员清理走管理面）。
// 表 bq_team_member。
type TeamMember struct {
	ID       uint64 `json:"id"`
	TeamSlug string `gorm:"size:32;uniqueIndex:uq_team_member,priority:1" json:"team_slug"`
	Username string `gorm:"size:64;uniqueIndex:uq_team_member,priority:2" json:"username"`
	// Role 团队角色（批次一百一十四 owner/member + 批次二百四十五 admin 档）：
	// owner=团队长（唯一可改角色/转让/删队）| admin=团队管理员（可管成员）| member=普通
	// 成员。建团即插 owner 行；存量团队 CreatedBy 兜底（IsOwner 双判）。
	Role string `gorm:"size:8;default:member" json:"role,omitempty"`
	// Source 成员来源（批次二百四十五 OIDC 双向回收安全阀）：manual=管理面手加（缺省，
	// 存量行同值永不回收）| oidc=登录同步（prune 开启时按本次 groups 全集差集回收）。
	Source    string    `gorm:"size:16;default:manual" json:"source,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (TeamMember) TableName() string { return "bq_team_member" }

// 团队角色与成员来源词表（批次一百一十四/二百四十五）。
const (
	TeamRoleOwner  = "owner"  // 团队长：唯一可改角色/转让/删队
	TeamRoleAdmin  = "admin"  // 团队管理员：可管成员（批次二百四十五角色细化）
	TeamRoleMember = "member" // 普通成员

	TeamMemberSourceManual = "manual" // 管理面手加（缺省；存量行同值）
	TeamMemberSourceOidc   = "oidc"   // OIDC 登录同步（prune 差集回收对象）
)

// InviteCode 注册邀请码（受控开放注册的闸门）：admin 生成、一次性消费、可作废。
// 表 bq_invite_code。
type InviteCode struct {
	Code      string     `gorm:"primaryKey;size:32" json:"code"`
	CreatedBy string     `gorm:"size:64" json:"created_by,omitempty"`
	UsedBy    string     `gorm:"size:64" json:"used_by,omitempty"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

func (InviteCode) TableName() string { return "bq_invite_code" }

// QuotaUsage 按身份按天的用量计数（匿名提问限额/注册 IP 限频共用，spec 决策 5/7）。
// 扣减走单条条件 UPDATE（used<limit 才自增），0 行=触顶——锚点 CAS 同款并发套路。
// 删会话不返还：计数独立于会话行，堵「删会话重置额度」。表 bq_quota_usage。
type QuotaUsage struct {
	// Identity 配额键：`anon:<client_id>` / `ip:<ip>` / `reg-ip:<ip>` / 用户名。
	Identity string `gorm:"size:80;uniqueIndex:uq_quota_identity_day,priority:1" json:"identity"`
	Day      string `gorm:"size:8;uniqueIndex:uq_quota_identity_day,priority:2" json:"day"` // 本地时区 YYYYMMDD
	Used     int    `json:"used"`
}

func (QuotaUsage) TableName() string { return "bq_quota_usage" }

// AccessLog HTTP 访问行为日志（spec §3）：IP/行为/记录三要素统一落库，admin 查询面。
// 不记请求体（凭证面脱敏红线）；探活/静态资源不记。表 bq_access_log。
type AccessLog struct {
	ID uint64    `json:"id"`
	Ts time.Time `gorm:"index" json:"ts"`
	// IP X-Forwarded-For 首跳（可伪造）；RemoteIP 直连地址——两列并记，反代场景
	// RemoteIP 恒为代理地址，XFF 伪造时两列对不上可甄别。
	IP       string `gorm:"size:64;index" json:"ip,omitempty"`
	RemoteIP string `gorm:"size:64" json:"remote_ip,omitempty"`
	// Identity 请求身份（operator sub / anon:<client_id>）；Role 身份角色。
	Identity string `gorm:"size:80;index" json:"identity,omitempty"`
	Role     string `gorm:"size:16" json:"role,omitempty"`
	Method   string `gorm:"size:8" json:"method,omitempty"`
	Path     string `gorm:"size:255;index" json:"path,omitempty"`
	// SessionID 会话域请求从 path 提取的会话 ID（非会话域请求留空）。
	SessionID string `gorm:"size:64;index" json:"session_id,omitempty"`
	Status    int    `json:"status,omitempty"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	UserAgent string `gorm:"size:255" json:"user_agent,omitempty"`
}

func (AccessLog) TableName() string { return "bq_access_log" }

// AuditLog 管理操作审计（批次二百六十六，企业级 P0）：与 bq_access_log（HTTP 行为面）
// 和 bq_event（运行过程面，会被保留清扫）互补——本表只收「谁在何时对什么管理资源做了
// 什么」，防篡改哈希链（Hash=sha256(PrevHash+canonical(row))，创世 prev=64 个"0"），
// append-only 无任何 UPDATE 路径，缺省永保留，并支持外发 SIEM（webhook HMAC/syslog）。
// Detail 用 text 列而非 jsonb：哈希链要求读回字节与写入字节逐位一致（PG jsonb 会
// 规范化重排键序，链校验即假断链）。表 bq_audit_log。
type AuditLog struct {
	ID uint64 `json:"id"`
	// Ts 写入前归一 UTC+微秒截断（PG timestamptz 精度上限）——链哈希对时间字节敏感。
	Ts     time.Time `gorm:"index" json:"ts"`
	Actor  string    `gorm:"size:80;index" json:"actor,omitempty"` // 操作者身份（用户名/机器身份）
	Role   string    `gorm:"size:16" json:"role,omitempty"`
	Action string    `gorm:"size:64;index" json:"action"` // 动作词表：域.资源.动作（service.Audit* 常量单源）
	// ResourceType/ResourceID 被操作资源（setting 键/凭证名/审批 ID/团队 slug…）。
	ResourceType string `gorm:"size:32;index" json:"resource_type,omitempty"`
	ResourceID   string `gorm:"size:128" json:"resource_id,omitempty"`
	IP           string `gorm:"size:64" json:"ip,omitempty"`
	Detail       []byte `gorm:"type:text" json:"detail,omitempty"` // 已脱敏 JSON（logredact）
	PrevHash     string `gorm:"size:64" json:"prev_hash"`
	Hash         string `gorm:"size:64" json:"hash"`
}

func (AuditLog) TableName() string { return "bq_audit_log" }

// SchemaMigration 版本化迁移账本（批次二百六十九）：AutoMigrate 恒为基线 v0，
// 编号迁移（internal/repo/migrate.go 注册表）逐笔落账——checksum 防注册表漂移，
// Applied 幂等判据。表 bq_schema_migrations。
type SchemaMigration struct {
	Version   int       `gorm:"primaryKey" json:"version"`
	Name      string    `gorm:"size:128" json:"name"`
	Checksum  string    `gorm:"size:64" json:"checksum"` // sha256(version|name)
	AppliedAt time.Time `json:"applied_at"`
}

func (SchemaMigration) TableName() string { return "bq_schema_migrations" }

// ChainResume 诊断链断点续跑锚点（批次三十八，对标 ZCode dynamic-workflow 的 journal
// 重放）：链运行中每完成一个只读节点（agent/tool）即增量落一行进度——进程崩溃后行保留，
// 用户以「同链+同输入」显式重跑时按 path 复用已完成节点的报告，不重复烧 LLM。链跑完
// 或被人工闸门终止即删行；deny-by-default 的中断收敛语义不变（恢复循环仍判 failed，
// 本表只服务显式续跑）。
type ChainResume struct {
	SessionID string `gorm:"primaryKey;size:64" json:"session_id"`
	ChainSlug string `gorm:"size:128" json:"chain_slug"`
	InputSHA  string `gorm:"size:64" json:"input_sha"` // 原始用户输入 sha256（flowInput 含历史会漂移，不可用）
	// Nodes 已完成只读节点进度（JSON 数组：path/ref/report 三字段，ref=专家 slug 或工具引用；
	// 复用时 path+ref 双重比对，链定义被编辑导致身份不符的节点不复用）。
	Nodes     string    `gorm:"type:text" json:"nodes"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (ChainResume) TableName() string { return "bq_chain_resume" }

// InstanceHeartbeat 实例心跳租约（批次一百三十三）：每副本后台周期 upsert 存活标记。
// RecoverInterrupted 借此判定他副本存活——心跳新鲜的副本名下 running 会话免检（长步骤
// 事件静默期不再被他副本按死主静默阈值误收）；租约过期的副本名下会话不等静默阈值
// 快速回收。行数=副本数，量级极小。表 bq_instance_heartbeat。
type InstanceHeartbeat struct {
	InstanceID string    `gorm:"primaryKey;size:64" json:"instance_id"`
	LastBeat   time.Time `json:"last_beat"`
}

func (InstanceHeartbeat) TableName() string { return "bq_instance_heartbeat" }

// Feedback 诊断质量反馈（批次四十七，对标 ZCode feedback 的「现场预填」形态）：
// 报告卡尾部一键提交（有帮助/有问题+备注），现场快照（会话/案例/报告首段）由服务端
// 从会话详情补齐——反馈与诊断结果天然可溯源。状态机 open→acked（管理面消费，v1 只
// 存不流转，管理查询走 DB/审计页扩展）。
type Feedback struct {
	ID        uint64    `json:"id"`
	SessionID string    `gorm:"size:64;index:idx_bq_feedback_session" json:"session_id"`
	CaseID    string    `gorm:"size:64" json:"case_id,omitempty"`
	Creator   string    `gorm:"size:64" json:"creator,omitempty"`   // 提交者（登录身份；匿名空）
	Kind      string    `gorm:"size:8" json:"kind"`                 // helpful|issue
	Comment   string    `gorm:"size:2000" json:"comment,omitempty"` // 问题备注（issue 时的具体说明）
	Report    string    `gorm:"type:text" json:"report,omitempty"`  // 提交时的报告首段快照（≤2000 字）
	CreatedAt time.Time `json:"created_at"`
}

func (Feedback) TableName() string { return "bq_feedback" }

// SessionTodo 会话任务清单跨副本存储（批次四十九）：多副本水平扩展下轮次可能被
// 任一副本认领，进程内 todo 会随副本漂移丢失——清单以单行 JSON 落 PG，任一副本的
// 认领轮都能读到同一份计划。表 bq_session_todo。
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
type MemoryAtom struct {
	ID uint64 `json:"id"`
	// SubjectKind 锚点类型：host|cluster|global（global 用空 Subject 参与一切召回）。
	SubjectKind string `gorm:"size:16;index:idx_bq_memory_subject,priority:1" json:"subject_kind"`
	// Subject 锚点值（host 名/IP 或集群名；global 为空串）。
	Subject    string `gorm:"size:128;index:idx_bq_memory_subject,priority:2" json:"subject,omitempty"`
	Assertion  string `gorm:"size:500" json:"assertion"`       // 规范化事实（一句话）
	Quote      string `gorm:"size:300" json:"quote,omitempty"` // 原文引用（≤200 字，溯源）
	Kind       string `gorm:"size:16;index" json:"kind"`       // fact|decision|preference
	Importance string `gorm:"size:8" json:"importance"`        // high|medium|low
	// Signature 创建期去重签名（sha256 hex，48 位截断），唯一索引。
	Signature    string  `gorm:"size:64;uniqueIndex:uq_bq_memory_signature" json:"-"`
	Status       string  `gorm:"size:16;index" json:"status"` // active|needs_review|superseded|deprecated
	SupersededBy *uint64 `json:"superseded_by,omitempty"`
	// SourceCaseID/SourceSessionID 溯源（人工新建时留空/填 manual）。
	SourceCaseID    string `gorm:"size:64" json:"source_case_id,omitempty"`
	SourceSessionID string `gorm:"size:64" json:"source_session_id,omitempty"`
	CreatedBy       string `gorm:"size:32" json:"created_by"` // distill|user|event（批次九十一 webhook sink=memory）
	// Embedding 断言向量（批次一百九十五 R1 语义检索）：JSON []float32（rag.embedding
	// 配置齐时建卡随写随存）；空=无向量（包含匹配兜底——增益件纪律，缺 embedder 不降级）。
	Embedding string `gorm:"type:text" json:"-"`
	// TeamID 团队维度（批次一百一十五）：空=global（全员可召回）；非空=bq_team.slug
	//（团队经验事实，成员召回 global+本队 两层；管理面成员可见本队行）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	Hits      int       `json:"hits"` // 召回命中计数（观测用）
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (MemoryAtom) TableName() string { return "bq_memory_atom" }

// MemorySubjectPage 患者画像页（批次八十一，对标 Octop EntityPage）：锚点级
// markdown 摘要，LLM 从 active 事实卡生成（mock 确定性占位）。UserNotes 独列
// 存储、生成路径永不触碰——比 Octop「重生成须保留用户区」更硬的隔离；事实卡
// 变更置 Dirty（管理面按需重生成，旧画像保留至新画像成功落库）。
type MemorySubjectPage struct {
	SubjectKind string    `gorm:"primaryKey;size:16" json:"subject_kind"`
	Subject     string    `gorm:"primaryKey;size:128" json:"subject"`
	Content     string    `gorm:"type:text" json:"content"`    // LLM/占位生成的画像 markdown
	UserNotes   string    `gorm:"type:text" json:"user_notes"` // 人工备注（生成永不覆写）
	Mock        bool      `json:"mock"`                        // true=mock 占位画像（供链路验收）
	Dirty       bool      `gorm:"index" json:"dirty"`          // 事实卡已变、画像待更新
	GeneratedAt time.Time `json:"generated_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (MemorySubjectPage) TableName() string { return "bq_memory_subject_page" }

// ImBinding IM 入站会话绑定（批次八十二，bq_im_binding）：同一 IM 会话锚点
// （channel:subject:chat_type）钉住同一扁鹊会话——跨消息续问、跨重启续绑
// （Octop session_key 同款；机器身份 creator=im:<channel>）。批次八十五群聊平面：
// 群绑定键改 `<channel>:group:<chat_id>`（shared）/`<channel>:group:<chat_id>:
// <sender>`（member，按成员各一会话），chat_id/sender_id/routing_mode 三列透出
// 群态（routing_mode 空=p2p 存量语义）。
type ImBinding struct {
	ID          uint64    `json:"id"`
	BindKey     string    `gorm:"size:192;uniqueIndex:uq_im_binding" json:"bind_key"` // 见结构注释（p2p 沿用旧形态）
	SessionID   string    `gorm:"size:64" json:"session_id"`
	Creator     string    `gorm:"size:64" json:"creator"`
	ChatID      string    `gorm:"size:64;index" json:"chat_id,omitempty"` // 群锚点（p2p 空=即 subject 本身）
	SenderID    string    `gorm:"size:64" json:"sender_id,omitempty"`     // member 档成员锚点
	RoutingMode string    `gorm:"size:8" json:"routing_mode,omitempty"`   // ""=p2p | shared | member
	UpdatedAt   time.Time `json:"updated_at"`
}

func (ImBinding) TableName() string { return "bq_im_binding" }

// ImChannel IM 入站通道配置行（批次九十三 DB 化单源，表 bq_im_channel）：真实通道
// （lark）在此声明、控制台 IM 页增删改启停、写后 Resync 动态生效。Slug=通道实例
// id，进会话绑定键（<slug>:<subject>:p2p），**建后不可改**（改名=孤儿绑定）。
// CredentialRef 名字直引凭证平面 type=lark 实例（密钥密封，不落本表）。
// yaml im.channels 降级为一次性幂等 seed 源（Source=conf 留痕）；loopback 通道
// 仍走 conf/env 装配不入库（调试件）。
type ImChannel struct {
	ID            uint   `gorm:"primaryKey" json:"id"`
	Slug          string `gorm:"size:64;uniqueIndex" json:"slug"`
	Kind          string `gorm:"size:32" json:"kind"` // v1=lark
	Enabled       bool   `json:"enabled"`
	Expert        string `gorm:"size:128" json:"expert"`         // 空=自动路由
	Entry         string `gorm:"size:64" json:"entry"`           // 缺省 incident
	Host          string `gorm:"size:128" json:"host"`           // 缺省 localhost
	GroupRouting  string `gorm:"size:16" json:"group_routing"`   // shared(缺省)|member
	CredentialRef string `gorm:"size:128" json:"credential_ref"` // 凭证实例名（type=lark）
	// TeamID 团队作用域（批次一百零四，入口平面团队化）：空=全局（现状语义，仅
	// admin 可管理）；非空=bq_team.slug——成员可管理本队通道，产出会话随入口落团
	//（成员只读可见，写仍限 admin）。演化批次九十四「机创会话不挂团队」：入口行
	// 挂了团队即随产出落团——入口是团队分配的，产出归属团队成立。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	Source    string    `gorm:"size:16" json:"source"` // conf|user
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (ImChannel) TableName() string { return "bq_im_channel" }

// Attachment 会话附件（批次八十三，对标 CubePlex 聊天附件面，表 bq_attachment）：
// 先传后绑——上传即落盘落库（session_id 空=未绑定，24h 启动清扫），创建/注入请求
// 带 file_ids 完成绑定；文本类内容在 HandleTask 按轮消费注入 LLM（consumed 标记），
// 路由词表只见原始输入不受附件污染（与跨轮历史同纪律）。落盘路径相对 storage 根。
type Attachment struct {
	ID        uint64    `json:"id"`
	FileID    string    `gorm:"size:32;uniqueIndex" json:"file_id"`        // 公开 ID（32 hex 随机）
	SessionID string    `gorm:"size:64;index" json:"session_id,omitempty"` // 空=未绑定
	Creator   string    `gorm:"size:64" json:"creator,omitempty"`          // 上传者身份（归属校验依据）
	Filename  string    `gorm:"size:255" json:"filename"`                  // sanitize 后展示名
	MimeType  string    `gorm:"size:128" json:"mime_type,omitempty"`       // 客户端 mime（缺省按扩展名猜）
	Kind      string    `gorm:"size:8" json:"kind"`                        // text|image|binary
	Size      int64     `json:"size"`
	Path      string    `gorm:"size:255" json:"-"` // 磁盘相对路径（不外露）
	Consumed  bool      `json:"consumed"`          // 已注入 LLM 轮
	CreatedAt time.Time `json:"created_at"`
}

func (Attachment) TableName() string { return "bq_attachment" }

// WebhookSource 通用 webhook 事件源（批次八十四，spec COMPETENCE_UPLIFT_SPEC §3，
// 对标 CubePlex triggers 管道）：外部事件按源接入——URL /api/v1/hooks/<name>，鉴权
// Bearer token 或 HMAC 签名（二选一按 signature_required），过滤/模板渲染后建会话
// （机器身份 creator=webhook:<name>）。告警 webhook（alert_svc，幂等+风暴合并+链路由
// 领域语义）保持独立并存不迁移——本平面是泛化新面不是替代。
type WebhookSource struct {
	ID         uint64 `json:"id"`
	Name       string `gorm:"size:64;uniqueIndex" json:"name"`       // slug：^[a-z0-9][a-z0-9-]{1,63}$（URL 段）
	Secret     string `gorm:"size:128" json:"-"`                     // 接入密钥（仅创建/重置响应返回一次，列表不外露）
	Entry      string `gorm:"size:16" json:"entry"`                  // incident|patrol|query|chain（healthcheck 无意义禁用）
	ExpertSlug string `gorm:"size:128" json:"expert_slug,omitempty"` // 显式绑定专家/链（链视图成员；空=自动路由）
	Host       string `gorm:"size:255" json:"host,omitempty"`        // 诊断目标（空=按事件文本自动识别）
	Cluster    string `gorm:"size:64" json:"cluster,omitempty"`      // K8s 集群目标（与 host 互斥语义）
	Filters    string `gorm:"type:text" json:"filters,omitempty"`    // JSON 数组 [{path,op,value}]，全部命中才放行
	Template   string `gorm:"type:text" json:"template,omitempty"`   // 会话输入模板 {{path}} 占位；空=载荷原文
	// Sink 事件去向（批次九十一）：空=建会话（现状）；memory=事件→事实卡候选
	//（needs_review 待裁决，机器身份 createdBy=event；锚点 host/cluster 必配一，不建会话）。
	Sink              string `gorm:"size:16" json:"sink,omitempty"`
	SignatureRequired bool   `gorm:"default:false" json:"signature_required"` // true=必须 HMAC-SHA256 签名头（不收裸 token）
	RatePerMin        int    `json:"rate_per_min,omitempty"`                  // 每分钟触发上限（0=不限；内存令牌，cluster 按副本计）
	Enabled           bool   `gorm:"default:true" json:"enabled"`
	// TeamID 团队作用域（批次一百一十二，入口平面团队化收官）：空=全局仅 admin；
	// 非空=成员可管本队源，事件产出会话随源落团（成员只读可见）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (WebhookSource) TableName() string { return "bq_webhook_source" }

// AlertRoute 告警→链/团队路由规则（批次一百一十二 DB 化：conf alert.chain_routes 降级
// 一次性幂等 seed 源，Origin=conf 留痕——复用 IM 通道 DB 化同套路）。按 id 升序首条
// 命中（seed 保序）；Severity/Source 空=任意档/任意源；Labels JSON map 全键值命中；
// Chain 空=纯挂团路由（不改动默认 severity 映射，仅落团）；命中路由的 TeamID 决定
// 告警产出会话的团队归属（未命中路由=全局机器会话）。表 bq_alert_route。
type AlertRoute struct {
	ID       uint64 `json:"id"`
	Name     string `gorm:"size:128" json:"name,omitempty"`    // 人读名（管理面展示；可空）
	Severity string `gorm:"size:16" json:"severity,omitempty"` // critical|warning|…（空=任意）
	Source   string `gorm:"size:64" json:"source,omitempty"`   // 告警源标识（空=任意）
	Labels   string `gorm:"type:text" json:"labels,omitempty"` // JSON map 全键值命中
	Chain    string `gorm:"size:128" json:"chain,omitempty"`   // 诊断链 slug（空=不绑链，纯落团路由）
	// TeamID 团队作用域：命中路由的告警产出会话落该团队（入口挂团语义）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	Enabled   bool      `json:"enabled"`
	Origin    string    `gorm:"size:16" json:"origin"` // conf|user（conf seed 留痕）
	CreatedBy string    `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (AlertRoute) TableName() string { return "bq_alert_route" }

// WebhookEvent 事件源触发留痕（管理面「最近触发」数据源；rejection 带原因可溯源）。
type WebhookEvent struct {
	ID        uint64    `json:"id"`
	Source    string    `gorm:"size:64;index:idx_bq_wh_evt_source,priority:1" json:"source"`
	Status    string    `gorm:"size:16;index:idx_bq_wh_evt_source,priority:2" json:"status"` // accepted|rejected
	Reason    string    `gorm:"size:64" json:"reason,omitempty"`                             // rejected 原因：bad_token|bad_signature|disabled|filtered|rate_limited|bad_payload|error
	SessionID string    `gorm:"size:64;index" json:"session_id,omitempty"`
	Payload   string    `gorm:"type:text" json:"payload,omitempty"` // 请求体快照（截 2000 字）
	CreatedAt time.Time `json:"created_at"`
}

func (WebhookEvent) TableName() string { return "bq_webhook_event" }

// Artifact 会话产物（批次八十六，spec COMPETENCE_UPLIFT_SPEC §5，对标 CubePlex
// artifacts 版本化交付物）：会话内可下载/可迭代的交付文件——报告导出、脚本、
// 数据件、显式登记的工具产物。同 (session, kind, title) 视为同一产物，重复登记
// 即追加版本（latest_seq 缓存当前版本号）；内容内联存储（文本类，上限 256KB），
// append-only 对齐 Event 纪律。
type Artifact struct {
	ID         uint64    `json:"id"`
	ArtifactID string    `gorm:"size:32;uniqueIndex" json:"artifact_id"`
	SessionID  string    `gorm:"size:64;index:idx_bq_artifact_session,priority:1" json:"session_id"`
	CaseID     string    `gorm:"size:64" json:"case_id,omitempty"`
	Kind       string    `gorm:"size:16;index:idx_bq_artifact_session,priority:2" json:"kind"` // script|report|data|file
	Title      string    `gorm:"size:128" json:"title"`
	LatestSeq  int       `json:"latest_seq"`
	CreatedBy  string    `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (Artifact) TableName() string { return "bq_artifact" }

// ArtifactVersion 产物版本（追加式；unique (artifact_id, seq)）。
type ArtifactVersion struct {
	ID         uint64    `json:"id"`
	ArtifactID string    `gorm:"size:32;uniqueIndex:uq_artifact_version,priority:1" json:"artifact_id"`
	Seq        int       `gorm:"uniqueIndex:uq_artifact_version,priority:2" json:"seq"`
	MimeType   string    `gorm:"size:128" json:"mime_type"`
	Size       int       `json:"size"`
	Content    string    `gorm:"type:text" json:"-"`
	Reason     string    `gorm:"size:32" json:"reason,omitempty"` // export|manual|tool
	Creator    string    `gorm:"size:64" json:"creator,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

func (ArtifactVersion) TableName() string { return "bq_artifact_version" }

// BrainBaseline 诊断大脑脑区分布基线（批次二百二十三，P2 参照系）：终态会话的
// 9 脑区事件分布按意图 target 分桶上云——localStorage 基线（每浏览器 ≤20 样本）
// 换浏览器/换人就归零，服务端桶让「跟同类会话比正常吗」跨浏览器/跨人可比。
// dist 与前端 utils/brain.ts REGION_DEFS 对齐（顺序敏感），JSON 数组落列；样本
// 只有分布计数无任何载荷内容（部署内共享，登录态读写）。
type BrainBaseline struct {
	ID        uint64    `json:"id"`
	Target    string    `gorm:"size:64;uniqueIndex:uq_brain_baseline,priority:1" json:"target"`     // 意图分桶键（intent_routed payload.target；'general' 兜底）
	SessionID string    `gorm:"size:64;uniqueIndex:uq_brain_baseline,priority:2" json:"session_id"` // upsert 幂等键
	Dist      string    `gorm:"type:text" json:"dist"`                                              // JSON 数组 [9]int64，与 REGION_DEFS 对齐
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"` // 桶内保留最近 20：超出按 updated_at 淘汰最旧
}

func (BrainBaseline) TableName() string { return "bq_brain_baseline" }
