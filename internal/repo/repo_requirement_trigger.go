// repo_requirement_trigger.go — 需求自动派发触发配置持久化（bq_requirement_trigger）。
//
// 现状：配置面全局/团队一份（team_id 唯一索引）；多副本防双发靠 next_run_at
// CAS 条件更新认领（见 ClaimDueRequirementTrigger）。租户形状=MemberOrGlobal，
// 可见性在服务层按 admin / 团队归属收口，这里统一 WithoutScope 底座读写。
package repo

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/oekit/gormx/tenant"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ListRequirementTriggers 全量配置（按作用域/主键排序；可见性由服务层裁剪）。
func ListRequirementTriggers(ctx context.Context, db *gorm.DB) ([]model.RequirementTrigger, error) {
	var out []model.RequirementTrigger
	err := db.WithContext(tenant.WithoutScope(ctx)).Order("team_id ASC, id ASC").Find(&out).Error
	return out, err
}

// GetRequirementTrigger 按主键取配置（不存在返回 gorm.ErrRecordNotFound）。
func GetRequirementTrigger(ctx context.Context, db *gorm.DB, id uint64) (*model.RequirementTrigger, error) {
	var row model.RequirementTrigger
	if err := db.WithContext(tenant.WithoutScope(ctx)).First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// GetRequirementTriggerByTeam 按作用域取配置（teamID 空=全局；不存在返回 nil, nil）。
func GetRequirementTriggerByTeam(ctx context.Context, db *gorm.DB, teamID string) (*model.RequirementTrigger, error) {
	var row model.RequirementTrigger
	err := db.WithContext(tenant.WithoutScope(ctx)).Where("team_id = ?", teamID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// CreateRequirementTrigger 新建配置（team_id 唯一索引裁并发双建）。
func CreateRequirementTrigger(ctx context.Context, db *gorm.DB, row *model.RequirementTrigger) error {
	return db.WithContext(tenant.WithoutScope(ctx)).Create(row).Error
}

// UpdateRequirementTriggerFields 条件更新配置字段（显式刷新 updated_at）；返回是否命中行。
func UpdateRequirementTriggerFields(ctx context.Context, db *gorm.DB, id uint64, fields map[string]any) (bool, error) {
	if len(fields) == 0 {
		return false, nil
	}
	fields["updated_at"] = time.Now()
	res := db.WithContext(tenant.WithoutScope(ctx)).Model(&model.RequirementTrigger{}).
		Where("id = ?", id).Updates(fields)
	return res.RowsAffected > 0, res.Error
}

// DeleteRequirementTrigger 删除配置；返回是否命中行。
func DeleteRequirementTrigger(ctx context.Context, db *gorm.DB, id uint64) (bool, error) {
	res := db.WithContext(tenant.WithoutScope(ctx)).Delete(&model.RequirementTrigger{}, id)
	return res.RowsAffected > 0, res.Error
}

// ListDueRequirementTriggers 到点配置（enabled=true 且 next_run_at <= now，按锚点升序）。
func ListDueRequirementTriggers(ctx context.Context, db *gorm.DB, now time.Time) ([]model.RequirementTrigger, error) {
	var out []model.RequirementTrigger
	err := db.WithContext(tenant.WithoutScope(ctx)).
		Where("enabled = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now).
		Order("next_run_at ASC, id ASC").Find(&out).Error
	return out, err
}

// ClaimDueRequirementTrigger 到点认领（多副本 CAS）：仅当仍启用且锚点仍 <= now 时
// 把 next_run_at 推进到 newNext；命中 1 行=本副本唯一 winner，0 行=已被他方认领/改期。
// 条件更新以 now 比较而非旧值等值——规避双方言时间字符串格式差异。
func ClaimDueRequirementTrigger(ctx context.Context, db *gorm.DB, id uint64, now, newNext time.Time) (bool, error) {
	res := db.WithContext(tenant.WithoutScope(ctx)).Model(&model.RequirementTrigger{}).
		Where("id = ? AND enabled = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", id, true, now).
		Update("next_run_at", newNext)
	return res.RowsAffected == 1, res.Error
}

// ListRequirementTriggerCandidates 触发扫描候选需求：状态闭集 + 作用域过滤；按最久
// 未更新优先（公平），上限 limit。chainDefault 为空时只取已绑定模板的需求（否则取了
// 也没法派发，会挤占候选窗口）。旧「已跑过」（有关联会话）由服务层批量过滤。
func ListRequirementTriggerCandidates(ctx context.Context, db *gorm.DB, teamID string, statuses []string, chainDefault string, limit int) ([]model.Requirement, error) {
	var out []model.Requirement
	q := db.WithContext(tenant.WithoutScope(ctx)).Model(&model.Requirement{}).
		Where("status IN ?", statuses)
	if teamID != "" {
		q = q.Where("team_id = ?", teamID)
	}
	if chainDefault == "" {
		q = q.Where("chain_slug <> ''")
	}
	err := q.Order("updated_at ASC, id ASC").Limit(limit).Find(&out).Error
	return out, err
}
