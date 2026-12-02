// Runner 执行机器（M3-A，spec 2026-12-02-loopforge-full-lifecycle §5.1/§5A.6）：
// 控制面只登记机器、接收心跳与负载；任务由 Runner 侧反向拉取（dial-out，NAT/防火墙
// 友好）。离线判定=心跳超时（DB 时间戳单源，不依赖任何 pod 内存态）。
//
// 三态词表（§5.1）：
//
//	platform 平台托管机器（43 等托管集群；回退档）
//	personal 个人绑定机器（owner 属主）
//	project  项目共享机器（team_id 归属团队；自动分配优先）
//
// 本表按目录型登记面设计（同 Team/AlertRoute 口径）：不设 creator 列，不走
// creator 强制谓词——执行机器是平台级共享资产，可见性由 service 守卫（admin 管理，
// 个人/团队档后续按 owner/team 放开）。created_by 仅审计溯源。
package model

import "time"

// RunnerKind* 执行机器三态（闭集）。
const (
	RunnerKindPlatform = "platform"
	RunnerKindPersonal = "personal"
	RunnerKindProject  = "project"
)

// ValidRunnerKind 词表守卫。
func ValidRunnerKind(k string) bool {
	switch k {
	case RunnerKindPlatform, RunnerKindPersonal, RunnerKindProject:
		return true
	}
	return false
}

// RunnerOfflineAfter 心跳超时门限（DB 时间戳派生在线态；Runner 侧约定 30s 一次心跳，
// 90s 未上报=离线）。
const RunnerOfflineAfter = 90 * time.Second

// Runner 执行机器登记行（表 bq_runner）。
type Runner struct {
	ID   uint64 `gorm:"primaryKey" json:"runner_id"`
	Name string `gorm:"size:128;not null;uniqueIndex" json:"name"`
	Kind string `gorm:"size:16;not null;default:platform;index" json:"kind"`
	// Owner 个人绑定机器的属主（kind=personal 必填；其余空）。
	Owner string `gorm:"size:64;index" json:"owner,omitempty"`
	// TeamID 项目共享机器的归属团队（kind=project 必填；其余空）。
	TeamID string `gorm:"size:32;index" json:"team_id,omitempty"`
	// TokenHash 心跳/拉任务令牌的 sha256（明文只在创建响应出现一次；不落库）。
	TokenHash string `gorm:"size:64;not null;index" json:"-"`
	// ConcurrencyLimit 并发上限（0=不设限；自动分配取 load_running < limit）。
	ConcurrencyLimit int `gorm:"not null;default:0" json:"concurrency_limit"`
	// AutoAssign 是否参与自动分配（false=只能显式指定）。
	AutoAssign bool `gorm:"not null;default:false" json:"auto_assign"`
	// Enabled 管理面启停（false=不派发）。
	Enabled bool `gorm:"not null;default:true" json:"enabled"`
	// LoadRunning 最近一次心跳上报的在跑任务数（离线后保留最后值，仅展示）。
	LoadRunning int `gorm:"not null;default:0" json:"load_running"`
	// LastSeenAt 最近心跳时刻（nil=从未上线；在线=now-last_seen_at<=RunnerOfflineAfter）。
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	// CreatedBy 建号人（审计溯源；不走 creator 谓词）。
	CreatedBy string    `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Runner) TableName() string { return "bq_runner" }

// RunnerOnline 在线判定单源（repo/service/前端 wire 同口径）。
func RunnerOnline(r *Runner, now time.Time) bool {
	return r != nil && r.LastSeenAt != nil && now.Sub(*r.LastSeenAt) <= RunnerOfflineAfter
}
