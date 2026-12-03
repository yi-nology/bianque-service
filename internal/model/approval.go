// 审批域：执行前的唯一硬门。审批单与「审批前请求快照」配套。
package model

import (
	"encoding/json"
	"time"
)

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
	// 列名 = creator（批733 列名统一 0006：created_by→creator，归入 gormx/tenant 强制
	// 谓词罩；Go 字段名与 json wire 不动，前端零影响）。
	CreatedBy string `gorm:"size:64;column:creator" json:"created_by,omitempty"`
	// ApprovedSteps 部分放行步骤集（批736）：JSON 数组（1-based 步骤序号，与
	// plan.Recommendation.Steps 对齐）；空串=全量放行（现状语义零破坏）。decide
	// 面承接变更管控「建议仅放行子集」评估的决策输入——执行器凭据按子集签发，
	// 未放行步骤以 SKIPPED 形态确定性跳过（不经 LLM 判断）。
	ApprovedSteps string     `gorm:"size:256" json:"approved_steps,omitempty"`
	DecisionNote  string     `json:"decision_note,omitempty"`
	ExpiresAt     time.Time  `json:"expires_at,omitempty"`
	DecidedAt     *time.Time `json:"decided_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at,omitempty"`
}

// Event 事件审计（append-only，禁止 UPDATE；SSE 与审计共同事件源）。表 bq_event。
