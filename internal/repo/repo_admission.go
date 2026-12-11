// repo_admission 入口准入台账的数据访问（批次五百二十五，方案 §3.2）。
//
// 写入口只有 RecordAdmission（由 internal/intake.Gate 独占调用）；其余是读侧：
// 回填（会话建成后）与诊断分桶。
package repo

import (
	"context"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// RecordAdmission 落一行判定（闸的唯一写入口）。
//
// nil 行 / nil db 一律 no-op：观测面缺失不得阻断业务——闸的契约是「判定照做、
// 台账尽力」。把落库失败升级成拒绝接单，等于让数据库抖动变成线上不接客。
func RecordAdmission(ctx context.Context, db *gorm.DB, row *model.AdmissionLog) error {
	if db == nil || row == nil {
		return nil
	}
	return db.WithContext(ctx).Create(row).Error
}

// BackfillAdmissionSession 回填会话 id（闸在会话建成后调用）。
//
// 为什么回填而不是「判定时就带上」：判定发生在建会话**之前**（闸必须在一切副作用
// 之前），此刻会话 id 还不存在。而这一列是台账与业务之间唯一的连接点，缺了它
// 复盘只能看到「判成什么」，看不到「落到哪个会话」。
//
// id==0（没记账）或 sessionID==""（没有会话）时 no-op：没有要连的两端。
func BackfillAdmissionSession(ctx context.Context, db *gorm.DB, id uint64, sessionID string) error {
	if db == nil || id == 0 || sessionID == "" {
		return nil
	}
	return db.WithContext(ctx).Model(&model.AdmissionLog{}).
		Where("id = ?", id).
		Update("session_id", sessionID).Error
}

// AdmissionBucket 分桶行（诊断面按 (scope, disposition, reason_code, cell) 分桶）。
//
// 四个键一起分桶的理由：只看 disposition 会把「同类处置的不同成因」混成一个数，
// 而「该调哪一格」正是要从成因分布里读出来的。
type AdmissionBucket struct {
	Scope       string
	Disposition string
	ReasonCode  string `gorm:"column:reason_code"`
	Cell        string
	Count       int64
}

// AdmissionWouldAccept 窗口内的判定总数与「判定为正」数。
//
// 两个数一起返回（而不是分两次调用）是为了让它们出自同一时刻的两条查询：
// 调用方拼出的比例若来自不同时刻，会得出一条不可能的比例（正数 > 总数）。
//
// 用 would_accept 列而不是按 disposition 重算：重算就是第二套判定——台账存的
// 是判定当时的结论，今天的规则不该改写昨天的账。
func AdmissionWouldAccept(ctx context.Context, db *gorm.DB, since time.Time) (accept int64, total int64, err error) {
	if db == nil {
		return 0, 0, nil
	}
	if err = db.WithContext(ctx).Model(&model.AdmissionLog{}).
		Where("created_at >= ?", since).
		Count(&total).Error; err != nil {
		return 0, 0, err
	}
	if err = db.WithContext(ctx).Model(&model.AdmissionLog{}).
		Where("created_at >= ?", since).
		Where("would_accept = ?", true).
		Count(&accept).Error; err != nil {
		return 0, 0, err
	}
	return accept, total, nil
}

// AdmissionBuckets 按四键分桶，取前 limit 桶（多 → 少）。limit<=0 取 20。
func AdmissionBuckets(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]AdmissionBucket, error) {
	if db == nil {
		return nil, nil
	}
	limit = clampLimitDefault(limit, 20)
	var out []AdmissionBucket
	err := db.WithContext(ctx).Model(&model.AdmissionLog{}).
		Select("scope, disposition, reason_code, cell, count(*) AS count").
		Where("created_at >= ?", since).
		Group("scope, disposition, reason_code, cell").
		Order("count DESC").
		Limit(limit).
		Scan(&out).Error
	return out, err
}
