// 外部来源接入域：工单来源与链接、用户反馈。
package model

import (
	"time"
)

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

type Feedback struct {
	ID        uint64 `json:"id"`
	SessionID string `gorm:"size:64;index:idx_bq_feedback_session" json:"session_id"`
	CaseID    string `gorm:"size:64" json:"case_id,omitempty"`
	Creator   string `gorm:"size:64" json:"creator,omitempty"`   // 提交者（登录身份；匿名空）
	Kind      string `gorm:"size:8" json:"kind"`                 // helpful|issue
	Comment   string `gorm:"size:2000" json:"comment,omitempty"` // 问题备注（issue 时的具体说明）
	Report    string `gorm:"type:text" json:"report,omitempty"`  // 提交时的报告首段快照（≤2000 字）
	// 治理面（0.11.0 LoopForge feedback triage 对齐）：open|resolved|dismissed。
	Status     string `gorm:"size:16;default:open;index:idx_bq_feedback_status" json:"status"`
	Assignee   string `gorm:"size:64" json:"assignee,omitempty"`
	TriageNote string `gorm:"size:2000" json:"triage_note,omitempty"`
	// SnoozeUntil 稍后处理截止（0.13.0）：NULL/过去=不在稍后；status=open 且未来=稍后处理。
	SnoozeUntil *time.Time `gorm:"index:idx_bq_feedback_snooze" json:"snooze_until,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (Feedback) TableName() string { return "bq_feedback" }

// SessionTodo 会话任务清单跨副本存储（批次四十九）：多副本水平扩展下轮次可能被
// 任一副本认领，进程内 todo 会随副本漂移丢失——清单以单行 JSON 落 PG，任一副本的
// 认领轮都能读到同一份计划。表 bq_session_todo。
