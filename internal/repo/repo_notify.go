// 通知扫描兜底数据访问（FR-11/12）：终态通知与身份违规推送的幂等游标/判据，
// 供 sweep 免 payload 重算；调用方为 notifier 与自动化扫描循环。
package repo

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// MarkSessionOutcomeNotified 终态通知已处理标记（FR-11/12 通知扫描兜底的幂等锚点）。
func MarkSessionOutcomeNotified(ctx context.Context, db *gorm.DB, sessionID string, at time.Time) error {
	return db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID).
		Update("outcome_notified_at", at).Error
}

// ListSessionsUnnotifiedOutcome 已终态但未标记通知的会话（通知扫描兜底数据源）：
// updated_at ≥ since 界定扫描窗口（终态行内容不再变化，窗口只用于收敛扫描量）。
func ListSessionsUnnotifiedOutcome(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).
		Where("status IN ? AND outcome_notified_at IS NULL AND updated_at >= ?",
			model.SessionTerminalStatuses, since).
		Order("updated_at ASC").Limit(limit).Find(&out).Error
	return out, err
}

// SessionHasFailedStep 会话是否存在 failed 环节（needs_review 的确定性重算判据——
// 与 HandleTask 收尾段「扫 failed 环节置 needs_review」同一语义，供扫描兜底免 payload 重算）。
func SessionHasFailedStep(ctx context.Context, db *gorm.DB, sessionID string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("session_id = ? AND status = ?", sessionID, model.SessionFailed).Count(&n).Error
	return n > 0, err
}

// ListUnnotifiedIdentityViolations 身份守卫违规中尚未推送 IM 的事件（通知扫描兜底数据源）：
// notified_at IS NULL 即未推送（identity-watch 实时路径推送后落标记；总线丢帧/进程崩溃
// 窗口内漏推的违规在此补推）。since 界定扫描窗口。用列标记而非 payload LIKE——payload
// 列在 SQLite/PG 侧分别是 BLOB/bytea，文本匹配不可移植。
func ListUnnotifiedIdentityViolations(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).
		Where("type = ? AND notified_at IS NULL AND created_at >= ?",
			"tool_identity_violation", since).
		Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListUnnotifiedApprovalRequests 审批创建事件中未落推送标记的（审批通知扫描兜底数据源）：
// notified_at IS NULL 即未处理——实时路径不落标记，pending 单由扫描恰好转一次
// 「补推/催办」后落标记。since 界定扫描窗口。用列标记而非 payload LIKE（同身份违规扫：
// payload 文本匹配在 SQLite/PG 侧不可移植）。
func ListUnnotifiedApprovalRequests(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).
		Where("type = ? AND notified_at IS NULL AND created_at >= ?",
			"approval_requested", since).
		Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// MarkEventNotified 事件级推送标记（identity-watch 兜底扫幂等锚点）。
func MarkEventNotified(ctx context.Context, db *gorm.DB, eventID uint64, at time.Time) error {
	return db.WithContext(ctx).Model(&model.Event{}).Where("id = ?", eventID).
		Update("notified_at", at).Error
}

// MarkSessionNeedsReview 会话 needs_review 标记持久化（通知扫描兜底读列的判据来源）。
func MarkSessionNeedsReview(ctx context.Context, db *gorm.DB, sessionID string) error {
	return db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID).
		Update("needs_review", true).Error
}
