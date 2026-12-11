// 用户资产作用域仓储（批次六百二十六）。黑名单单表，两层同表（layer 区分）。
package repo

import (
	"context"
	"strings"

	"github.com/oekit/gormx"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ListUserAssetToggles 取某用户两层禁用行（username 空=无，返回 nil）。
func ListUserAssetToggles(ctx context.Context, db *gorm.DB, username string) ([]model.UserAssetToggle, error) {
	if strings.TrimSpace(username) == "" {
		return nil, nil
	}
	var out []model.UserAssetToggle
	err := db.WithContext(ctx).Where("username = ?", username).Find(&out).Error
	return out, err
}

// ReplaceUserAssetToggles **整层全量替换**（username × layer）：事务内先删后插。
//
// 语义与 SetExpertSkills 同款：调用方给的 toggles 就是该层的**完整禁用集**（空集=该层
// 全允许）。只删本层——管理员层与本人层互不覆盖。toggles 的 Username/Layer 由本函数
// 按入参覆写（防调用方拼错层键把行写进别人名下）。
func ReplaceUserAssetToggles(ctx context.Context, db *gorm.DB, username, layer string, toggles []model.UserAssetToggle) error {
	return gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		if err := tx.Where("username = ? AND layer = ?", username, layer).
			Delete(&model.UserAssetToggle{}).Error; err != nil {
			return err
		}
		if len(toggles) == 0 {
			return nil
		}
		rows := make([]model.UserAssetToggle, 0, len(toggles))
		for _, t := range toggles {
			t.Username = username
			t.Layer = layer
			t.Disabled = true // 黑名单只存禁用行；调用方无需关心
			rows = append(rows, t)
		}
		return tx.Create(&rows).Error
	})
}
