// SessionShare 聚合数据访问：只读分享 token 的存取（token 制，可撤销）。
package repo

import (
	"context"
	"errors"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// UpsertActiveSessionShare 取或建会话的活跃分享：已有活跃（未撤销）分享原样返回
//（链接稳定，重复点分享不给新 token）；无活跃则换新 token 建行。
func UpsertActiveSessionShare(ctx context.Context, db *gorm.DB, sessionID, token, createdBy string) (*model.SessionShare, error) {
	var row model.SessionShare
	err := db.WithContext(ctx).Where(&model.SessionShare{SessionID: sessionID}).First(&row).Error
	if err == nil {
		if row.RevokedAt == nil {
			return &row, nil
		}
		// 撤销过：复活同一行（换新 token，撤销标记清除）
		row.Token, row.RevokedAt, row.CreatedAt = token, nil, time.Now()
		if err := db.WithContext(ctx).Model(&model.SessionShare{}).
			Where(&model.SessionShare{SessionID: sessionID}).
			Updates(map[string]any{"token": row.Token, "revoked_at": nil, "created_at": row.CreatedAt}).Error; err != nil {
			return nil, err
		}
		return &row, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	row = model.SessionShare{Token: token, SessionID: sessionID, CreatedBy: createdBy, CreatedAt: time.Now()}
	if err := db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// RevokeSessionShare 撤销会话的活跃分享（无活跃=幂等成功）。
func RevokeSessionShare(ctx context.Context, db *gorm.DB, sessionID string) error {
	now := time.Now()
	return db.WithContext(ctx).Model(&model.SessionShare{}).
		Where("session_id = ? AND revoked_at IS NULL", sessionID).
		Update("revoked_at", now).Error
}

// GetSessionShareByToken 按token取分享（仅活跃）；不存在/已撤销 → ErrRecordNotFound 语义由调用方转换。
func GetSessionShareByToken(ctx context.Context, db *gorm.DB, token string) (*model.SessionShare, error) {
	var row model.SessionShare
	err := db.WithContext(ctx).Where("token = ? AND revoked_at IS NULL", token).First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// GetActiveSessionShare 会话的活跃分享（无=零值/false）。
func GetActiveSessionShare(ctx context.Context, db *gorm.DB, sessionID string) (model.SessionShare, bool, error) {
	var row model.SessionShare
	err := db.WithContext(ctx).Where(&model.SessionShare{SessionID: sessionID}).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.SessionShare{}, false, nil
	}
	if err != nil {
		return model.SessionShare{}, false, err
	}
	if row.RevokedAt != nil {
		return model.SessionShare{}, false, nil
	}
	return row, true, nil
}

var _ = time.Now
