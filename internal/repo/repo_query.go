// repo_query.go — gorm 单行查询样板收敛（泛型单源）：First + ErrRecordNotFound 的两种
// 业务口径（无行=nil 降级 / 无行=404 业务错误）此前 12 处逐份手写，新增聚合按口径选
// helper 即可，不再复制骨架。
package repo

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// firstOrNil 单行查询，无行返回 (nil, nil)（调用方按「无记录」降级）。
func firstOrNil[T any](ctx context.Context, db *gorm.DB, query func(*gorm.DB) *gorm.DB) (*T, error) {
	var row T
	err := query(db.WithContext(ctx)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// getOr404 单行查询，无行转 404 业务错误（文案须含资源标识，供 handler 直接回给调用方）。
func getOr404[T any](ctx context.Context, db *gorm.DB, query func(*gorm.DB) *gorm.DB, notFound string) (*T, error) {
	var row T
	err := query(db.WithContext(ctx)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("%s", notFound)
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}
