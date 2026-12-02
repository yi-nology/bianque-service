// repo_runner.go -- 执行机器登记面存储层（M3-A，spec §5.1/§5A.6）。
//
// 目录型共享资产：本表无 creator 列，不走 creator 强制谓词（同 Team/AlertRoute 口径）；
// 可见性/写权由 service 守卫。心跳/负载上报与派发选择都只读写 DB —— 控制面多副本时
// 任一副本可接待注册/心跳（§5A.6），离线判定用 DB 时间戳而非 pod 内存。
package repo

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ErrRunnerNotFound runner missing.
var ErrRunnerNotFound = errors.New("runner not found")

// CreateRunner inserts a runner row.
func CreateRunner(ctx context.Context, db *gorm.DB, m *model.Runner) error {
	return db.WithContext(ctx).Create(m).Error
}

// GetRunner fetch by PK.
func GetRunner(ctx context.Context, db *gorm.DB, id uint64) (*model.Runner, error) {
	var m model.Runner
	err := db.WithContext(ctx).First(&m, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRunnerNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// GetRunnerByTokenHash machine-auth lookup（心跳/拉任务令牌单源）.
func GetRunnerByTokenHash(ctx context.Context, db *gorm.DB, hash string) (*model.Runner, error) {
	var m model.Runner
	err := db.WithContext(ctx).First(&m, "token_hash = ?", hash).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRunnerNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// ListRunners 全量名册（管理面；顺序=创建先后稳定）。
func ListRunners(ctx context.Context, db *gorm.DB) ([]model.Runner, error) {
	var out []model.Runner
	if err := db.WithContext(ctx).Order("id asc").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateRunnerFields 条件字段更新（service 已做词表/权限校验）。
func UpdateRunnerFields(ctx context.Context, db *gorm.DB, id uint64, fields map[string]any) error {
	res := db.WithContext(ctx).Model(&model.Runner{}).Where("id = ?", id).Updates(fields)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrRunnerNotFound
	}
	return nil
}

// DeleteRunner 删除登记行（历史派发引用保留为悬空 ID，语义=机器已下线）。
func DeleteRunner(ctx context.Context, db *gorm.DB, id uint64) error {
	res := db.WithContext(ctx).Delete(&model.Runner{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrRunnerNotFound
	}
	return nil
}

// HeartbeatRunner 心跳落库（last_seen_at + 在跑负载；离线判定的事实源）。
func HeartbeatRunner(ctx context.Context, db *gorm.DB, id uint64, running int, at time.Time) error {
	res := db.WithContext(ctx).Model(&model.Runner{}).Where("id = ?", id).Updates(map[string]any{
		"last_seen_at": at,
		"load_running": running,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrRunnerNotFound
	}
	return nil
}

// RunnerCandidates 自动分配候选集（enabled+auto_assign；在线/容量/优先级在 service 判，
// 便于单测钉判据而不依赖 SQL 方言）。
func RunnerCandidates(ctx context.Context, db *gorm.DB) ([]model.Runner, error) {
	var out []model.Runner
	if err := db.WithContext(ctx).
		Where("enabled = ? AND auto_assign = ?", true, true).
		Order("id asc").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}
