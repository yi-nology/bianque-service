package model

import "time"

// Effect 统一副作用队列（方案 §4.2）：**先落库再执行**。
//
// 问题（方案原文）：IM 推送、工单回写、告警转发、通知各自有重试逻辑、各自有失败口径，
// 没有「先落库再执行」，也没有「暂时不能做 ≠ 失败」。这张表是那三件事的公共底座。
//
// 三条设计约束（写在结构体上，因为它们是列语义而不是实现细节）：
//
//  1. **UNIQUE(kind,key) 是重入语义的唯一载体**：同键重入不是插入第二行，而是
//     替换 payload 并立即到期、**队列顺序不变**（id 不变 ⇒ 保序的 kind 真的保序）。
//     没有这个唯一索引，「重入」就得靠调用方自觉，而本仓的历史形态正是靠自觉。
//  2. **Attempts 只计失败**：认领、执行成功、以及 Later（延后）都不累加。方案判据 3
//     「Later 一万次 ⇒ attempts 仍 0」就是这条；写成「认领即累加」会让被背压按住的
//     正常任务看起来像连续失败。
//  3. **NotBefore 一列两用**：既是「到期时刻」（退避写这里），也是「在途租约」
//     （认领时推到 now+lease）——认领必须原子（见 repo.ClaimDueEffects 的 CAS），
//     否则多副本/多 worker 会双发。
type Effect struct {
	ID uint64 `json:"id"`
	// Kind 副作用类别（notice|relay|delivery|writeback|push；值域与并发/退避表
	// 单源在 internal/effects/spec.go）。
	Kind string `gorm:"size:16;not null;uniqueIndex:idx_bq_effect_kind_key,priority:1;index:idx_bq_effect_due,priority:1" json:"kind"`
	// Key 幂等键（调用方给，如 session:<id>:final）——同 (kind,key) 恒一行。
	Key string `gorm:"size:191;not null;uniqueIndex:idx_bq_effect_kind_key,priority:2" json:"key"`
	// Payload 执行所需的全部数据（JSON）——执行器不许回头查业务表取值，
	// 否则「先落库再执行」会退化成「执行时再读一遍当刻状态」。
	Payload string `gorm:"type:text" json:"payload"`
	// NotBefore 最早可执行时刻；缺省 = 纪元（**新列必须有默认值**，方案判据 4）。
	NotBefore time.Time `gorm:"not null;default:'1970-01-01 00:00:00';index:idx_bq_effect_due,priority:2" json:"not_before"`
	// Attempts 失败次数（缺省 0：迁移兼容 + Later 不累加的判据面）。
	Attempts  int       `gorm:"not null;default:0" json:"attempts"`
	LastError string    `gorm:"type:text" json:"last_error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Effect) TableName() string { return "bq_effect" }

// EffectDeadLetter 死信哨兵时刻：重试耗尽的效果把 NotBefore 推到这里——
// **留在表里可见**（排障要看得到「这批没送达」），但永不再到期。
// 用这个哨兵而不是删除：删了就等于「悄悄成功」，而本仓最忌讳的正是静默。
var EffectDeadLetter = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
