// repoalertroute.go — 告警→链/团队路由规则（批次一百一十二 DB 化）数据访问。本层只管
// 存取——校验/守卫/conf seed 在 service 层；匹配次序=id 升序（conf seed 保序语义）。
package repo

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// ListAlertRoutes 全量路由行（id 升序=匹配次序）。
func ListAlertRoutes(ctx context.Context, db *gorm.DB) ([]model.AlertRoute, error) {
	rows := make([]model.AlertRoute, 0, 8)
	err := db.WithContext(ctx).Order("id").Find(&rows).Error
	return rows, err
}

// EnabledAlertRoutes 启用中路由（匹配热路径）。
func EnabledAlertRoutes(ctx context.Context, db *gorm.DB) ([]model.AlertRoute, error) {
	rows := make([]model.AlertRoute, 0, 8)
	err := db.WithContext(ctx).Where("enabled = ?", true).Order("id").Find(&rows).Error
	return rows, err
}

// GetAlertRoute 单路由行；不存在 gorm.ErrRecordNotFound（调用方判别）。
func GetAlertRoute(ctx context.Context, db *gorm.DB, id uint64) (*model.AlertRoute, error) {
	var row model.AlertRoute
	err := db.WithContext(ctx).First(&row, id).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// CreateAlertRoute 新建路由行。
func CreateAlertRoute(ctx context.Context, db *gorm.DB, row *model.AlertRoute) error {
	return db.WithContext(ctx).Create(row).Error
}

// SaveAlertRoute 全字段更新。
func SaveAlertRoute(ctx context.Context, db *gorm.DB, row *model.AlertRoute) error {
	return db.WithContext(ctx).Save(row).Error
}

// DeleteAlertRoute 删路由行，返回是否命中。
func DeleteAlertRoute(ctx context.Context, db *gorm.DB, id uint64) (bool, error) {
	n := db.WithContext(ctx).Delete(&model.AlertRoute{}, id).RowsAffected
	return n > 0, nil
}

// SetAlertRouteEnabled 启停翻转（列级防并发覆写）。
func SetAlertRouteEnabled(ctx context.Context, db *gorm.DB, id uint64, enabled bool) error {
	return db.WithContext(ctx).Model(&model.AlertRoute{}).Where("id = ?", id).
		Updates(map[string]any{"enabled": enabled}).Error
}

// CountAlertRoutesByOrigin 签名幂等 seed 用：同 Origin+关键列组合计数。
func CountAlertRoutesByOrigin(ctx context.Context, db *gorm.DB, origin string, severity, source, labels, chain string) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.AlertRoute{}).
		Where("origin = ? AND severity = ? AND source = ? AND labels = ? AND chain = ?",
			origin, severity, source, labels, chain).
		Count(&n).Error
	return n, err
}
