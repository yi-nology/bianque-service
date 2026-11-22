// Package model 会话已读游标（批六四八未读标记数据面）：per-(user, session) 一行，
// 语义=「终态落定后没打开过 = 未读（报告等看）」——运行中会话不挂未读（实况存在感
// 由 LiveActivity 承担，未读只答「跑完了等回看」这一问）。判据在查询面：
// unread = status 终态 && (read_at 零值 || updated_at > read_at)。
//
// ⚠️ updated_at 是「任意列变更即前跳」的代理锚（模型开关/挂团队等非内容写也会前跳），
// 终态会话被这类写擦一下会短暂转未读，下次打开即消——已知的可接受噪声（真内容写入
// （环节/终态）必然前跳，误报方向是「多提醒一次」，不会漏提醒）。
package model

import "time"

// SessionRead 已读游标行（复合主键：同一会话每人各持自己的游标，团队共享面互不覆盖）。
type SessionRead struct {
	UserID    string `gorm:"primaryKey;size:64;column:user_id" json:"user_id"`
	SessionID string `gorm:"primaryKey;size:64;column:session_id" json:"session_id"`
	ReadAt    time.Time
}

// TableName 表名（tables_test 的 registrations/migrateAll 对账三方之一）。
func (SessionRead) TableName() string { return "bq_session_read" }
