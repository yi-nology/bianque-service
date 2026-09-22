// 插件（领域包）运行时登记数据访问（批次五十三市场运行时，spec §2.4）：
// boot 播种 core、安装流 upsert market、包级启停、卸载删行。
package repo

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ListPlugins 全量插件登记行。
func ListPlugins(ctx context.Context, db *gorm.DB) ([]model.Plugin, error) {
	var out []model.Plugin
	err := db.WithContext(ctx).Find(&out).Error
	return out, err
}

// GetPlugin 取单个插件行（不存在返回 nil, nil）。
func GetPlugin(ctx context.Context, db *gorm.DB, name string) (*model.Plugin, error) {
	var p model.Plugin
	err := db.WithContext(ctx).Where("name = ?", name).First(&p).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// UpsertPlugin 幂等登记/更新（name 冲突则更新元数据；Disabled/InstalledAt 不被覆盖——
// 升级保留用户启停组合与首次安装时间，启停走 SetPluginDisabled）。
func UpsertPlugin(ctx context.Context, db *gorm.DB, p *model.Plugin) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "name"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"source", "origin", "version", "api_version", "fingerprint", "updated_at"}),
	}).Create(p).Error
}

// SetPluginDisabled 包级启停（仅状态列 + 操作者）。
func SetPluginDisabled(ctx context.Context, db *gorm.DB, name string, disabled bool, operator string) error {
	return db.WithContext(ctx).Model(&model.Plugin{}).Where("name = ?", name).
		Updates(map[string]any{"disabled": disabled, "updated_by": operator}).Error
}

// DeletePlugin 卸载删行。
func DeletePlugin(ctx context.Context, db *gorm.DB, name string) error {
	return db.WithContext(ctx).Where("name = ?", name).Delete(&model.Plugin{}).Error
}

// ListDisabledPlugins 包级禁用名单（boot/seed 与 reload 跳过用）。
func ListDisabledPlugins(ctx context.Context, db *gorm.DB) ([]string, error) {
	var out []string
	err := db.WithContext(ctx).Model(&model.Plugin{}).Where("disabled = ?", true).Pluck("name", &out).Error
	return out, err
}
