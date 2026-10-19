// 事件域：append-only 事件审计表（SSE 与审计的共同事件源，禁止 UPDATE）。
package model

import (
	"encoding/json"
	"time"
)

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
