// repo_im.go — IM 会话绑定存取（批次八十二，bq_im_binding）。
package repo

import (
	"context"
	"errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// ErrImBindingNotFound 绑定不存在（404 语义）。
var ErrImBindingNotFound = errors.New("im binding not found")

// GetImBinding 取绑定；无 → (nil, nil)。
func GetImBinding(ctx context.Context, db *gorm.DB, bindKey string) (*model.ImBinding, error) {
	return firstOrNil[model.ImBinding](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("bind_key = ?", bindKey)
	})
}

// UpsertImBinding 建绑定（唯一键命中则改指新会话——旧会话失效重建路径）。
func UpsertImBinding(ctx context.Context, db *gorm.DB, bindKey, sessionID, creator string) (*model.ImBinding, error) {
	return UpsertImBindingMeta(ctx, db, &model.ImBinding{BindKey: bindKey, SessionID: sessionID, Creator: creator})
}

// UpsertImBindingMeta 带群态元数据的绑定 upsert（批次八十五：chat_id/sender/routing
// 随键写入；命中行同步刷元数据——p2p 存量行首次群路径不涉及，字段零值不回写污染）。
func UpsertImBindingMeta(ctx context.Context, db *gorm.DB, bind *model.ImBinding) (*model.ImBinding, error) {
	var row model.ImBinding
	err := db.WithContext(ctx).Where("bind_key = ?", bind.BindKey).First(&row).Error
	if err == nil {
		row.SessionID, row.Creator = bind.SessionID, bind.Creator
		row.ChatID, row.SenderID, row.RoutingMode = bind.ChatID, bind.SenderID, bind.RoutingMode
		return &row, db.WithContext(ctx).Save(&row).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err := db.WithContext(ctx).Create(bind).Error; err != nil {
		return nil, err
	}
	return bind, nil
}

// ListImBindings 管理列表（新→旧）。
func ListImBindings(ctx context.Context, db *gorm.DB, limit int) ([]model.ImBinding, error) {
	limit = ClampLimitFallback(limit)
	var out []model.ImBinding
	err := db.WithContext(ctx).Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}
