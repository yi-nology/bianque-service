// 诊断质量反馈数据访问（批次四十七，bq_feedback）：创建 + 管理列表。
package repo

import (
	"context"
	"errors"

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

// ── 会话任务清单跨副本存储（批次四十九）──

// GetSessionTodoRow 取会话任务清单行；无行返回 (nil, nil)。
func GetSessionTodoRow(ctx context.Context, db *gorm.DB, sessionID string) (*model.SessionTodo, error) {
	var row model.SessionTodo
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// SaveSessionTodoRow 保存任务清单行（upsert）。
func SaveSessionTodoRow(ctx context.Context, db *gorm.DB, row *model.SessionTodo) error {
	return db.WithContext(ctx).Save(row).Error
}

// DeleteSessionTodoRow 清空任务清单行。
func DeleteSessionTodoRow(ctx context.Context, db *gorm.DB, sessionID string) error {
	return db.WithContext(ctx).Where("session_id = ?", sessionID).Delete(&model.SessionTodo{}).Error
}

// ── 会话同类授权（批次五十一）──

// CreateSessionGrant 写会话同类授权（同会话同 grant_key 唯一，重复授予幂等保留首任
// 操作者）。
func CreateSessionGrant(ctx context.Context, db *gorm.DB, g *model.SessionGrant) error {
	return db.WithContext(ctx).Create(g).Error
}

// GetSessionGrant 取会话同类授权；无 → (nil, nil)。
func GetSessionGrant(ctx context.Context, db *gorm.DB, sessionID, grantKey string) (*model.SessionGrant, error) {
	var row model.SessionGrant
	err := db.WithContext(ctx).Where("session_id = ? AND grant_key = ?", sessionID, grantKey).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}
