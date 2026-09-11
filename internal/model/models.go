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
	ID           uint64 `json:"id,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	CaseID       string `gorm:"index" json:"case_id,omitempty"`
	Owner        string `gorm:"size:64" json:"owner,omitempty"`           // 认领副本（worker 拉起语义）
	PendingInput string `gorm:"type:text" json:"pending_input,omitempty"` // 待编排输入（dispatcher 认领后消费）
	// PendingClarify 消歧澄清挂起态：上一轮路由反问的消歧关键词（如「审计」）。下一轮输入
	// 先按该关键词的消歧规则做确定性分支匹配（澄清衔接），命中即直派、不赌语义面；空 = 无挂起。
	PendingClarify string `gorm:"size:64" json:"pending_clarify,omitempty"`
	Entry          string `gorm:"size:16" json:"entry,omitempty"` // incident|patrol|query
	Host           string `json:"host,omitempty"`
	Status         string `gorm:"size:24;index" json:"status,omitempty"` // created|running|waiting_approval|succeeded|failed|cancelled
	CurrentStep    string `gorm:"size:64" json:"current_step,omitempty"` // 当前 agent_slug
	Title          string `json:"title,omitempty"`
	FinalReport    string `gorm:"type:text" json:"final_report,omitempty"` // 渲染后 Markdown（用户可见，禁 JSON dump）
	TraceID        string `json:"trace_id,omitempty"`

	// LLM 用量汇总（C2 加速列：PublishUsage 收到 llm_usage 时同步累加；明细以 bq_event 事件流为准）。
	PromptTokens     int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens int64   `json:"completion_tokens,omitempty"`
	LLMCalls         int64   `json:"llm_calls,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"` // 成本估算（conf llm.pricing 计价；未配价=0）

	CreatedAt time.Time `json:"created_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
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
	DecisionNote      string          `json:"decision_note,omitempty"`
	ExpiresAt         time.Time       `json:"expires_at,omitempty"`
	DecidedAt         *time.Time      `json:"decided_at,omitempty"`
	CreatedAt         time.Time       `json:"created_at,omitempty"`
}

// Event 事件审计（append-only，禁止 UPDATE；SSE 与审计共同事件源）。表 bq_event。
type Event struct {
	ID        uint64          `json:"id,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	CaseID    string          `json:"case_id,omitempty"`
	StepID    *uint64         `json:"step_id,omitempty"`
	Type      string          `gorm:"size:32;index" json:"type,omitempty"` // session_created|intent_routed|dispatch_denied|...
	Level     string          `json:"level,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	CreatedAt time.Time       `json:"created_at,omitempty"`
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

// McpToggle MCP server 运行时启停（页面管理；配置层 enabled 仍是硬关——两者取与）。
// 表 bq_mcp_toggle。运行时禁用=派发时工具不可见（agent 会话内如实降级告知），
// Pool 进程不杀（零流量闲置，agentkit 无断连 API）。
type McpToggle struct {
	Server    string    `gorm:"primaryKey;size:128" json:"server"`
	Disabled  bool      `json:"disabled"`
	UpdatedBy string    `gorm:"size:64" json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (McpToggle) TableName() string { return "bq_mcp_toggle" }

// Credential 凭证实例（凭证平面）：payload AES-256-GCM 加密落库，Masked 为掩码视图 JSON，
// API 永不回传明文（spec 2026-09-11-credential-plane-design §6）。
type Credential struct {
	ID             uint       `gorm:"primaryKey" json:"id"`
	Name           string     `gorm:"size:64;uniqueIndex" json:"name"` // 实例名（=SSH 别名，spec §6.5）
	Type           string     `gorm:"size:32;index" json:"type"`       // ssh / kubeconfig / ...
	PayloadEnc     string     `gorm:"type:text" json:"-"`              // base64(nonce||ct||tag)，任何响应不序列化
	Masked         string     `gorm:"type:text" json:"masked"`         // 掩码视图 JSON（写入时随算随存）
	Labels         string     `gorm:"size:512" json:"labels"`          // JSON []string，v1 仅展示
	Enabled        bool       `json:"enabled"`
	LastTestAt     *time.Time `json:"last_test_at"`
	LastTestOK     *bool      `json:"last_test_ok"`
	LastTestReason string     `gorm:"size:512" json:"last_test_reason"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (Credential) TableName() string { return "bq_credential" }
