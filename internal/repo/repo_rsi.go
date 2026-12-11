// repo_rsi.go -- RSI 改进任务存储层（M5-C1）。
// 目录型治理数据（admin 面；created_by 仅审计，不进 creator 谓词）。
package repo

import (
	"context"
	"errors"

	"github.com/oekit/gormx"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ErrRSITaskNotFound task missing.
var ErrRSITaskNotFound = errors.New("rsi task not found")

// CreateRSITask inserts a task row.
func CreateRSITask(ctx context.Context, db *gorm.DB, m *model.RSITask) error {
	return db.WithContext(ctx).Create(m).Error
}

// GetRSITask fetch by PK.
func GetRSITask(ctx context.Context, db *gorm.DB, id uint64) (*model.RSITask, error) {
	var m model.RSITask
	err := db.WithContext(ctx).First(&m, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRSITaskNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// ListRSITasks 最近任务（updated_at 倒序，limit 钳 1..200）。
func ListRSITasks(ctx context.Context, db *gorm.DB, limit int) ([]model.RSITask, error) {
	limit = clampLimitFallback(limit, 50, 200)
	var out []model.RSITask
	err := db.WithContext(ctx).Order("updated_at desc, id desc").Limit(limit).Find(&out).Error
	return out, err
}

// UpdateRSITaskFields 条件字段更新（service 已做状态机/必填校验）。
func UpdateRSITaskFields(ctx context.Context, db *gorm.DB, id uint64, fields map[string]any) error {
	res := db.WithContext(ctx).Model(&model.RSITask{}).Where("id = ?", id).Updates(fields)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrRSITaskNotFound
	}
	return nil
}

// AdvanceRSITask 状态 CAS 迁移 + 同笔字段更新（from 不匹配 ⇒ false：并发已被他人推进）。
// fields 不允许覆盖 state（由本函数统一写）。
func AdvanceRSITask(ctx context.Context, db *gorm.DB, id uint64, from, to string, fields map[string]any) (bool, error) {
	updates := map[string]any{"state": to}
	for k, v := range fields {
		if k != "state" {
			updates[k] = v
		}
	}
	res := db.WithContext(ctx).Model(&model.RSITask{}).
		Where("id = ? AND state = ?", id, from).Updates(updates)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// AdvanceRSITaskWithHistory 状态 CAS 迁移 + 同事务落迁移留痕（#8）。
// transition 的 From/To 由调用方填；TaskID 以入参 id 为准（防错位）。
func AdvanceRSITaskWithHistory(ctx context.Context, db *gorm.DB, id uint64, from, to string,
	fields map[string]any, tr *model.RSITransition) (bool, error) {
	updates := map[string]any{"state": to}
	for k, v := range fields {
		if k != "state" {
			updates[k] = v
		}
	}
	ok := false
	err := gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		res := tx.Model(&model.RSITask{}).Where("id = ? AND state = ?", id, from).Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		ok = true
		if tr != nil {
			tr.TaskID = id
			tr.FromState, tr.ToState = from, to
			return tx.Create(tr).Error
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return ok, nil
}

// ListRSITransitions 任务迁移历史（时间正序：故事线从提议到当前）。
func ListRSITransitions(ctx context.Context, db *gorm.DB, taskID uint64, limit int) ([]model.RSITransition, error) {
	limit = clampLimitFallback(limit, 100, 200)
	var out []model.RSITransition
	err := db.WithContext(ctx).Where("task_id = ?", taskID).Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}
