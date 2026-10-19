// 自动化域：定时任务与其运行记录。
package model

import (
	"time"
)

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
