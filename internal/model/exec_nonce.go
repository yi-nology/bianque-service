package model

import "time"

// ExecNonce mint 执行凭据的一次性核销行（M1d，表 bq_exec_nonce）。
//
// 背景（m0-verdicts #9 + 批742 实读订正）：decide-token 的一次性由
// repo.ConsumeToken（bq_approval CAS）持久保证；但派发时现签的 per-step
// mint token（MintExecToken，各自 nonce）的一次性只由 ask-ops 工具进程的
// **进程内 nonce map** 保证——子进程重启即窗口（TTL 10min 封顶）。本表把
// 一次性核销上移到引擎派发站（engine 有 DB；先核销后派发同一纪律）：
// 派发前 INSERT 一次性核销行，撞唯一键 = 重放 → 拒绝派发；工具侧进程内
// nonce 保留为第二层防御。
//
// 无 creator 列：机器作用域表（同 bq_effect_action 族），不进租户表面。
type ExecNonce struct {
	ID uint64 `gorm:"primaryKey"`
	// Nonce 唯一索引（one-time 判据面；不用 PK 形态——SQLite PK 冲突码 1555 与
	// 方言 IsUniqueViolation 的 2067 判据不同族，唯一索引统一冲突形态）。
	Nonce      string `gorm:"uniqueIndex;size:64"`
	ApprovalID string `gorm:"size:64;index"`
	CreatedAt  time.Time
}

func (ExecNonce) TableName() string { return "bq_exec_nonce" }
