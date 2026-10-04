// 通用 webhook 事件源数据访问（批次八十四，bq_webhook_source / bq_webhook_event）。
package repo

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// CreateWebhookSource 插入事件源。
func CreateWebhookSource(ctx context.Context, db *gorm.DB, s *model.WebhookSource) error {
	return db.WithContext(ctx).Create(s).Error
}

// ListWebhookSources 全量事件源（管理列表；量级小不分页）。
func ListWebhookSources(ctx context.Context, db *gorm.DB) ([]model.WebhookSource, error) {
	var out []model.WebhookSource
	err := db.WithContext(ctx).Order("id ASC").Find(&out).Error
	return out, err
}

// GetWebhookSource 按名取源；无 → (nil, nil)。
func GetWebhookSource(ctx context.Context, db *gorm.DB, name string) (*model.WebhookSource, error) {
	return firstOrNil[model.WebhookSource](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("name = ?", name)
	})
}

// SaveWebhookSource 整行更新（Update 入口先取后改后存）。
func SaveWebhookSource(ctx context.Context, db *gorm.DB, s *model.WebhookSource) error {
	return db.WithContext(ctx).Save(s).Error
}

// DeleteWebhookSource 按名删源；返回删除行数。
func DeleteWebhookSource(ctx context.Context, db *gorm.DB, name string) (int64, error) {
	res := db.WithContext(ctx).Where("name = ?", name).Delete(&model.WebhookSource{})
	return res.RowsAffected, res.Error
}

// CreateWebhookEvent 追加触发留痕。
func CreateWebhookEvent(ctx context.Context, db *gorm.DB, e *model.WebhookEvent) error {
	return db.WithContext(ctx).Create(e).Error
}

// ListWebhookEvents 最近触发留痕（新→旧；source 空=全源）。
func ListWebhookEvents(ctx context.Context, db *gorm.DB, source string, limit int) ([]model.WebhookEvent, error) {
	limit = ClampLimitFallback(limit)
	q := db.WithContext(ctx).Order("id DESC").Limit(limit)
	if source != "" {
		q = q.Where("source = ?", source)
	}
	var out []model.WebhookEvent
	err := q.Find(&out).Error
	return out, err
}

// PruneWebhookEvents 清理留痕（启动清扫：保留窗口外全删）；返回删除行数。
// before 用 time.Time（timestamptz 列需时间类型编码——曾传 int64 秒值致 DELETE
// 恒败 "cannot find encode plan"，事件表无限增长，2026-10-04 生产日志实弹修复）。
func PruneWebhookEvents(ctx context.Context, db *gorm.DB, before time.Time) (int64, error) {
	res := db.WithContext(ctx).Where("created_at < ?", before).
		Delete(&model.WebhookEvent{})
	return res.RowsAffected, res.Error
}
