// repo_eval.go — 评测域持久化（批次九十七，G5）：bq_eval_set / bq_eval_run / bq_eval_case。
package repo

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ErrEvalSetNotFound / ErrEvalRunNotFound 域内哨兵。
var (
	ErrEvalSetNotFound = errors.New("评测案例集不存在")
	ErrEvalRunNotFound = errors.New("评测运行不存在")
)

func CreateEvalSet(ctx context.Context, db *gorm.DB, s *model.EvalSet) error {
	return db.WithContext(ctx).Create(s).Error
}

func GetEvalSet(ctx context.Context, db *gorm.DB, id uint64) (*model.EvalSet, error) {
	var row model.EvalSet
	err := db.WithContext(ctx).First(&row, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrEvalSetNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func ListEvalSets(ctx context.Context, db *gorm.DB) ([]model.EvalSet, error) {
	var out []model.EvalSet
	err := db.WithContext(ctx).Order("id DESC").Find(&out).Error
	return out, err
}

func CreateEvalRun(ctx context.Context, db *gorm.DB, r *model.EvalRun) error {
	return db.WithContext(ctx).Create(r).Error
}

// GetEvalRun 取运行行。
func GetEvalRun(ctx context.Context, db *gorm.DB, id uint64) (*model.EvalRun, error) {
	var row model.EvalRun
	err := db.WithContext(ctx).First(&row, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrEvalRunNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func ListEvalRuns(ctx context.Context, db *gorm.DB, limit int) ([]model.EvalRun, error) {
	var out []model.EvalRun
	err := db.WithContext(ctx).Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}

// UpdateEvalRun 运行行回写（进度/终态；调用方持最新行原位保存）。
func UpdateEvalRun(ctx context.Context, db *gorm.DB, r *model.EvalRun) error {
	return db.WithContext(ctx).Model(&model.EvalRun{}).Where("id = ?", r.ID).
		Updates(map[string]any{
			"status": r.Status, "done": r.Done, "route_hits": r.RouteHits,
			"note": r.Note, "updated_at": time.Now(),
		}).Error
}

func CreateEvalCaseResult(ctx context.Context, db *gorm.DB, c *model.EvalCaseResult) error {
	return db.WithContext(ctx).Create(c).Error
}

func ListEvalCaseResults(ctx context.Context, db *gorm.DB, runID uint64) ([]model.EvalCaseResult, error) {
	var out []model.EvalCaseResult
	err := db.WithContext(ctx).Where(&model.EvalCaseResult{RunID: runID}).Order("id ASC").Find(&out).Error
	return out, err
}
