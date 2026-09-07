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
	ID           uint64    `json:"id,omitempty"`
	SessionID    string    `json:"session_id,omitempty"`
	CaseID       string    `json:"case_id,omitempty"`
	Owner        string    `gorm:"size:64" json:"owner,omitempty"`           // 认领副本（worker 拉起语义）
	PendingInput string    `gorm:"type:text" json:"pending_input,omitempty"` // 待编排输入（dispatcher 认领后消费）
	Entry        string    `gorm:"size:16" json:"entry,omitempty"`           // incident|patrol|query
	Host         string    `json:"host,omitempty"`
	Status       string    `gorm:"size:24;index" json:"status,omitempty"` // created|running|waiting_approval|succeeded|failed|cancelled
	CurrentStep  string    `gorm:"size:64" json:"current_step,omitempty"` // 当前 agent_slug
	Title        string    `json:"title,omitempty"`
	FinalReport  string    `gorm:"type:text" json:"final_report,omitempty"` // 渲染后 Markdown（用户可见，禁 JSON dump）
	TraceID      string    `json:"trace_id,omitempty"`
	CreatedAt    time.Time `json:"created_at,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// CaseStep 案例环节（状态机节点；层级编排 = ParentStepID 树）。表 bq_case_step。
type CaseStep struct {
	ID           uint64          `json:"id,omitempty"`
	CaseID       string          `json:"case_id,omitempty"`
	SessionID    string          `json:"session_id,omitempty"`
	ParentStepID *uint64         // 层级编排父环节；nil = 顶层环节 `json:"parent_step_id,omitempty"`
	Seq          int             // 环节序号 `json:"seq,omitempty"`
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
	CaseID            string          `json:"case_id,omitempty"`
	SessionID         string          `json:"session_id,omitempty"`
	StepID            uint64          `json:"step_id,omitempty"`
	PlanReport        json.RawMessage `gorm:"serializer:json;type:text;not null" json:"plan_report,omitempty"` // 方案报告快照
	PlanHash          string          `gorm:"size:64;not null" json:"plan_hash,omitempty"`                     // sha256(plan_report)，防原样重提
	RequestType       string          `gorm:"size:32;not null" json:"request_type,omitempty"`                  // kill|restart|package_install|fsck|delete|upgrade...
	RiskLevel         int             `gorm:"not null" json:"risk_level,omitempty"`                            // 1-4 终值（LLM 评估只升不降）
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

// Lease 选主租约（worker.LeaseStore PG 实现）。表 bq_lease。
type Lease struct {
	Key       string    `gorm:"column:key;primaryKey;size:64" json:"key"`
	Holder    string    `gorm:"size:128" json:"holder"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (Session) TableName() string  { return "bq_session" }
func (CaseStep) TableName() string { return "bq_case_step" }
func (Approval) TableName() string { return "bq_approval" }
func (Event) TableName() string    { return "bq_event" }
