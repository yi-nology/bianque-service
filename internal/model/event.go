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
	// NotifiedAt 事件级推送标记（扫描兜底的收敛锚点）：NULL = 扫描还要看它。
	//
	// **它不等于「送达过」**（批次五百三十九显式化）：两种收敛都落这一列——
	//  ①真的送达了；②这条事件**永久无法处理**（如 approval_requested 指向的审批单已
	//    不存在）。落②的理由是收敛而非成功：不落它，这条事件会永久霸占按 id 升序的
	//    扫描窗口（每轮重新读到、又重新跳过），攒够 Limit 条就把整条补推扫描饿死。
	// 所以读这一列的人问的必须是「扫描还该不该看它」，不是「用户收到没有」——后一个
	// 问题只能由投递侧的证据回答。
	//
	// 当前用于 tool_identity_violation 与 approval_requested；值不外露、不进时间线视图。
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
