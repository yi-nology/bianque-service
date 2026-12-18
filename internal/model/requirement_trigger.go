// 需求自动派发触发配置（LoopForge 定时任务「LOOP 触发」对齐，spec §6.3）。
//
// 语义：按 cron 扫描选定状态、尚未跑过工作流（无关联会话）的需求，用需求自身绑定
// 的工作流模板（优先）或本配置的默认模板派发一次 LOOP（chain 会话 + 回链）。
// 每作用域一份配置：TeamID=” 为全局（仅 admin 管理）；非空为团队配置。
// 多副本防双发：NextRunAt 是到点认领锚点（CAS 条件更新），谁认领谁扫描。
package model

import "time"

// RequirementTrigger 需求触发配置行（表 bq_requirement_trigger）。
type RequirementTrigger struct {
	ID     uint64 `gorm:"primaryKey" json:"id"`
	TeamID string `gorm:"size:32;not null;uniqueIndex;default:''" json:"team_id"` // ''=全局；非空=团队作用域
	// Enabled 不带 GORM default:true：GORM 对带 default 的零值字段会省略 INSERT 导致
	// 显式 enabled=false 落库被 DB 缺省覆盖（43 实弹抓到）；无 default 标签时零值照常参与插入。
	Enabled        bool       `gorm:"not null" json:"enabled"`
	CronExpr       string     `gorm:"size:64;not null" json:"cron_expr"`       // 5 字段 cron 或 @daily/@every 简语
	Statuses       string     `gorm:"size:64;not null" json:"statuses"`        // CSV：open,in_progress（派发可选状态闭集）
	ChainSlug      string     `gorm:"size:128" json:"chain_slug"`              // 默认工作流模板（需求自身已绑定则优先需求绑定）
	MaxDispatch    int        `gorm:"not null;default:10" json:"max_dispatch"` // 单次扫描最多成功派发数（1..10）
	NextRunAt      *time.Time `json:"next_run_at,omitempty"`                   // 下次到点锚点（CAS 认领判据）
	LastRunAt      *time.Time `json:"last_run_at,omitempty"`                   // 上次扫描时刻（手动/定时共用）
	LastStatus     string     `gorm:"size:16" json:"last_status"`              // success|failed|partial（空=从未运行）
	LastError      string     `gorm:"size:512" json:"last_error,omitempty"`    // 上次失败/部分失败摘要
	LastScanned    int        `json:"last_scanned"`                            // 上次命中候选数（含已跑过/无模板）
	LastDispatched int        `json:"last_dispatched"`                         // 上次成功派发数
	UpdatedBy      string     `gorm:"size:64" json:"updated_by,omitempty"`     // 最后保存人（到点以该身份执行，LoopForge 同款）
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (RequirementTrigger) TableName() string { return "bq_requirement_trigger" }

// ValidTriggerStatus 触发扫描允许的需求状态闭集（仅未闭环的可派发状态）。
func ValidTriggerStatus(s string) bool {
	return s == ReqStatusOpen || s == ReqStatusInProgress
}
