// 平台插拔 toggle 数据访问：专家插拔与 MCP server 运行时启停（spec §4 / 技能·MCP 管理批次）。
package repo

import (
	"context"
	"errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ─── ExpertToggle ───

// ListExpertToggles 全量插拔行。
func ListExpertToggles(ctx context.Context, db *gorm.DB) ([]model.ExpertToggle, error) {
	var out []model.ExpertToggle
	err := db.WithContext(ctx).Find(&out).Error
	return out, err
}

// UpsertExpertToggle 双方言 upsert（slug 冲突则更新状态/操作者/时间/技能覆盖）。
func UpsertExpertToggle(ctx context.Context, db *gorm.DB, t *model.ExpertToggle) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "slug"}},
		DoUpdates: clause.AssignmentColumns([]string{"disabled", "updated_by", "updated_at", "skills_override"}),
	}).Create(t).Error
}

// GetExpertToggle 取单个插拔行（不存在返回 nil, nil）。
func GetExpertToggle(ctx context.Context, db *gorm.DB, slug string) (*model.ExpertToggle, error) {
	var t model.ExpertToggle
	err := db.WithContext(ctx).Where("slug = ?", slug).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// DeleteExpertTogglesNotIn 漂移清理：包卸载后残留的 toggle 行（重装同名包即重置启用）。
func DeleteExpertTogglesNotIn(ctx context.Context, db *gorm.DB, slugs []string) error {
	q := db.WithContext(ctx).Where("1=1")
	if len(slugs) > 0 {
		q = q.Where("slug NOT IN ?", slugs)
	}
	return q.Delete(&model.ExpertToggle{}).Error
}

// ─── McpToggle ───

// ListMcpToggles 全量启停行。
func ListMcpToggles(ctx context.Context, db *gorm.DB) ([]model.McpToggle, error) {
	var out []model.McpToggle
	err := db.WithContext(ctx).Find(&out).Error
	return out, err
}

// GetMcpToggle 取单个启停行（不存在返回 nil, nil）。
func GetMcpToggle(ctx context.Context, db *gorm.DB, server string) (*model.McpToggle, error) {
	var t model.McpToggle
	err := db.WithContext(ctx).Where("server = ?", server).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// UpsertMcpToggle 双方言 upsert（server 冲突则更新状态/操作者/时间）。
func UpsertMcpToggle(ctx context.Context, db *gorm.DB, t *model.McpToggle) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "server"}},
		DoUpdates: clause.AssignmentColumns([]string{"disabled", "updated_by", "updated_at"}),
	}).Create(t).Error
}
