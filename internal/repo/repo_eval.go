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

// UpdateEvalRunProgress 运行进度回写（done/route_hits）——**刻意不写 status**。
//
// 病根（批次五百五十六 B 审查实弹）：进度回写发生在**案例执行之后**，而回写用的
// 行快照是**循环开头**读的旧行；旧写法整行回写（含 status）⇒ 管理面刚落的
// cancelled 被旧快照的 running 覆盖 ⇒「点了停止仍继续跑下一条案例」。
// ⇒ 写入面按意图拆开：进度只碰 done/route_hits，状态只走 TransitionEvalRunStatus。
func UpdateEvalRunProgress(ctx context.Context, db *gorm.DB, r *model.EvalRun) error {
	return db.WithContext(ctx).Model(&model.EvalRun{}).Where("id = ?", r.ID).
		Updates(map[string]any{
			"done": r.Done, "route_hits": r.RouteHits, "updated_at": time.Now(),
		}).Error
}

// TransitionEvalRunStatus 运行状态机推进（running → 终态，单向）。
//
// 条件更新（WHERE status='running'）= **先到者胜、终态不可被后写者覆盖**：
// 管理面「停止」与 runner 收口并发时，先落终态者定案（取消落在案例执行途中 ⇒
// 终态 cancelled，不会被随后的收口改写成 succeeded）。
// 返回是否命中：false = 该运行已非 running（已终态），调用方按幂等/冲突处理，
// **不得**改写状态。
func TransitionEvalRunStatus(ctx context.Context, db *gorm.DB, id uint64, status string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.EvalRun{}).
		Where("id = ? AND status = ?", id, model.EvalRunRunning).
		Updates(map[string]any{"status": status, "updated_at": time.Now()})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func CreateEvalCaseResult(ctx context.Context, db *gorm.DB, c *model.EvalCaseResult) error {
	return db.WithContext(ctx).Create(c).Error
}

func ListEvalCaseResults(ctx context.Context, db *gorm.DB, runID uint64) ([]model.EvalCaseResult, error) {
	var out []model.EvalCaseResult
	err := db.WithContext(ctx).Where(&model.EvalCaseResult{RunID: runID}).Order("id ASC").Find(&out).Error
	return out, err
}
