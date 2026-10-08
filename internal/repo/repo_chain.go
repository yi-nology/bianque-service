// ChainTemplate 聚合数据访问（控制台自定义诊断链，spec 2026-09-18-chain-v2-workflow §5）。
package repo

import (
	"context"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"
)

// CreateChainTemplate 新建链模板。先查后插给确定 409（双方言不依赖 gorm 错误翻译），
// slug 唯一索引仍是并发双建的最后防线（竞态窗口内的原始约束错误按 500 冒泡，可接受）。
func CreateChainTemplate(ctx context.Context, db *gorm.DB, t *model.ChainTemplate) error {
	var n int64
	if err := db.WithContext(ctx).Model(&model.ChainTemplate{}).
		Where("slug = ?", t.Slug).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return conflictChainSlug(t.Slug)
	}
	return db.WithContext(ctx).Create(t).Error
}

// GetChainTemplate 取单条（不存在 404）。
func GetChainTemplate(ctx context.Context, db *gorm.DB, id string) (*model.ChainTemplate, error) {
	return getOr404[model.ChainTemplate](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("id = ?", id)
	}, fmt.Sprintf("链模板不存在: %s", id))
}

// GetChainTemplateBySlug 按 slug 取单条（批次二百四十一派发闸专用；notfound 返回
// 原始错误——调用方按「包声明链不落本表」回落放行，勿当 404 直出）。
func GetChainTemplateBySlug(ctx context.Context, db *gorm.DB, slug string) (*model.ChainTemplate, error) {
	var out model.ChainTemplate
	if err := db.WithContext(ctx).Where("slug = ?", slug).First(&out).Error; err != nil {
		return nil, err
	}
	return &out, nil
}

// ListChainTemplates 全量模板（新建在前，同 ListAutomations 次序）。
func ListChainTemplates(ctx context.Context, db *gorm.DB) ([]model.ChainTemplate, error) {
	var out []model.ChainTemplate
	err := db.WithContext(ctx).Order("created_at DESC, id DESC").Find(&out).Error
	return out, err
}

// ListEnabledChainTemplates 启用集（启动装配与 reload merge 的数据源）。
func ListEnabledChainTemplates(ctx context.Context, db *gorm.DB) ([]model.ChainTemplate, error) {
	var out []model.ChainTemplate
	err := db.WithContext(ctx).Where("enabled = ?", true).Order("created_at ASC").Find(&out).Error
	return out, err
}

// UpdateChainTemplateSpec 更新可编辑字段（spec/name/description；启停走 SetChainTemplateEnabled）。
func UpdateChainTemplateSpec(ctx context.Context, db *gorm.DB, id string, name, description string, spec []byte) error {
	return db.WithContext(ctx).Model(&model.ChainTemplate{}).Where("id = ?", id).Updates(map[string]any{
		"name": name, "description": description, "spec": spec,
	}).Error
}

// SetChainTemplateEnabled 启停（行不存在返回 false）。
func SetChainTemplateEnabled(ctx context.Context, db *gorm.DB, id string, enabled bool) (bool, error) {
	res := db.WithContext(ctx).Model(&model.ChainTemplate{}).Where("id = ?", id).
		Update("enabled", enabled)
	return res.RowsAffected > 0, res.Error
}

// DeleteChainTemplate 硬删（仅停用态可删由服务层裁决；此处纯落库面）。
func DeleteChainTemplate(ctx context.Context, db *gorm.DB, id string) (bool, error) {
	res := db.WithContext(ctx).Where("id = ?", id).Delete(&model.ChainTemplate{})
	return res.RowsAffected > 0, res.Error
}

// CountChainAutomations 绑定该链 slug 的 automation 数（删除前置裁决：绑定时拒绝删）。
func CountChainAutomations(ctx context.Context, db *gorm.DB, slug string) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.Automation{}).
		Where("entry = ? AND expert_slug = ?", "chain", slug).Count(&n).Error
	return n, err
}

func conflictChainSlug(slug string) error {
	return ekiterrors.NewConflictError("链 slug 已被占用: " + slug)
}
