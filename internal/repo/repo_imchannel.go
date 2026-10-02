// ImChannel 聚合数据访问：IM 入站通道配置行（批次九十三 DB 化单源）。本层只管
// 存取——校验/凭证引用/动态生效在 service/im_svc 与 im.Manager.Resync。
package repo

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// ListImChannels 全量通道行（slug 升序，控制台列表稳定展示）。
func ListImChannels(ctx context.Context, db *gorm.DB) ([]model.ImChannel, error) {
	rows := make([]model.ImChannel, 0, 8)
	err := db.WithContext(ctx).Order("slug").Find(&rows).Error
	return rows, err
}

// GetImChannelBySlug 单通道行；不存在返回 gorm.ErrRecordNotFound（调用方判别）。
func GetImChannelBySlug(ctx context.Context, db *gorm.DB, slug string) (*model.ImChannel, error) {
	var row model.ImChannel
	err := db.WithContext(ctx).Where(&model.ImChannel{Slug: slug}).First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// CreateImChannel 新建通道行（slug 唯一索引兜底并发重名）。
func CreateImChannel(ctx context.Context, db *gorm.DB, row *model.ImChannel) error {
	return db.WithContext(ctx).Create(row).Error
}

// UpdateImChannel 全字段更新（slug 建后不可改的约束在 service 层拒收；本层按主键 Save）。
func UpdateImChannel(ctx context.Context, db *gorm.DB, row *model.ImChannel) error {
	return db.WithContext(ctx).Save(row).Error
}

// DeleteImChannel 删通道行（会话绑定保留——历史留痕，绑定键永不命中即无害）。
func DeleteImChannel(ctx context.Context, db *gorm.DB, slug string) error {
	return db.WithContext(ctx).Where(&model.ImChannel{Slug: slug}).Delete(&model.ImChannel{}).Error
}

// SetImChannelEnabled 启停翻转（Update 列级防并发覆写其他字段）。
func SetImChannelEnabled(ctx context.Context, db *gorm.DB, slug string, enabled bool) error {
	return db.WithContext(ctx).Model(&model.ImChannel{}).
		Where(&model.ImChannel{Slug: slug}).
		Updates(map[string]any{"enabled": enabled}).Error
}
