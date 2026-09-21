// 诊断质量反馈数据访问（批次四十七，bq_feedback）：创建 + 管理列表。
package repo

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// CreateFeedback 插入反馈。
func CreateFeedback(ctx context.Context, db *gorm.DB, f *model.Feedback) error {
	return db.WithContext(ctx).Create(f).Error
}

// ListFeedback 管理列表（新→旧；limit 钳制语义同审批列表）。
func ListFeedback(ctx context.Context, db *gorm.DB, limit int) ([]model.Feedback, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []model.Feedback
	err := db.WithContext(ctx).Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}

// CountFeedbackBySession 同会话反馈数（防刷：v1 软限制供调用方参考）。
func CountFeedbackBySession(ctx context.Context, db *gorm.DB, sessionID string) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.Feedback{}).
		Where("session_id = ?", sessionID).Count(&n).Error
	return n, err
}
