// RSI 状态迁移留痕（#8）：每次 Advance 落一行，详情抽屉展示「问题→提案→…→发布/回滚」
// 的时间线。此前只存任务当前字段，审计只能看 updated_at，无法回答「谁在何时推进到哪」。
package model

import "time"

// RSITransition 一条状态迁移（表 bq_rsi_transition）。
type RSITransition struct {
	ID        uint64 `gorm:"primaryKey" json:"id"`
	TaskID    uint64 `gorm:"not null;index" json:"task_id"`
	FromState string `gorm:"size:32;not null" json:"from_state"`
	ToState   string `gorm:"size:32;not null" json:"to_state"`
	Actor     string `gorm:"size:64" json:"actor,omitempty"`
	// Note 本次推进的关键依据（草稿引用/验证运行/发布版本/回滚原因；可空）。
	Note      string    `gorm:"size:500" json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// TableName 表名（bq_ 前缀单源）。
func (RSITransition) TableName() string { return "bq_rsi_transition" }
