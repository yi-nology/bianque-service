// CaseStep 聚合数据访问：环节 CRUD/状态机守卫迁移/报告与错误落库/执行分布聚合。
package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/goagent-kernel/contract"
	"github.com/oagentkit/goagent-kernel/statemachine"
	"gorm.io/gorm"
)

// CreateStep 插入环节。
func CreateStep(ctx context.Context, db *gorm.DB, s *model.CaseStep) error {
	return db.WithContext(ctx).Create(s).Error
}

// NextSessionSeq 会话内环节序号取号（批次一百四十九）：跨轮累加——多轮持续对话此前
// 每轮从传入 seq 重来，同 seq 双行打穿时间线/环节树排序。非严格原子：并行扇出的极端
// 并发窗口内可能同 seq（与既有基线持平不劣化，展示序非治理序）；轮间串行保证跨轮
// 严格单调。runAgentStep 单一创建点调用，传入 seq 仍是轮内下界（取号更小则保传入）。
func NextSessionSeq(ctx context.Context, db *gorm.DB, sessionID string) (int, error) {
	var seq int
	err := db.WithContext(ctx).Raw(
		`SELECT COALESCE(MAX(seq),0)+1 FROM bq_case_step WHERE session_id = ?`, sessionID).
		Scan(&seq).Error
	return seq, err
}

// GetStep 按 ID 取环节。
func GetStep(ctx context.Context, db *gorm.DB, id uint64) (*model.CaseStep, error) {
	return getOr404[model.CaseStep](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("id = ?", id)
	}, fmt.Sprintf("环节 %d 不存在", id))
}

// ListStepsBySession 会话全部环节（seq 排序）。
func ListStepsBySession(ctx context.Context, db *gorm.DB, sessionID string) ([]model.CaseStep, error) {
	// 唯一调用方是 API 会话详情——report_json 是控制台"本步结果"展示面；
	// parent/seq/depth/起止时间是控制台调用树与耗时展示的数据源（spec 2026-09-09 决策 5）。
	var out []model.CaseStep
	err := db.WithContext(ctx).Model(&model.CaseStep{}).
		Select("id", "parent_step_id", "seq", "depth", "agent_slug", "step_type", "status",
			"error", "report_json", "started_at", "finished_at").
		Where("session_id = ?", sessionID).Order("seq ASC, id ASC").
		Find(&out).Error
	return out, err
}

// TransitionStep 条件迁移环节状态（statemachine 转移表硬守卫 + 条件 UPDATE 双保险——
// 守卫此前只存在于注释层，非法转移（如 created→succeeded）会照常落库）。
// from 空 = 不校验前置态（恢复/纠偏路径专用，转移表校验同样跳过）。
// 成功时按需补 started_at/finished_at。返回 false = 竞态失败（他方已迁移/非法前置态）。
func TransitionStep(ctx context.Context, db *gorm.DB, id uint64, from, to string) (bool, error) {
	if from != "" {
		if err := statemachine.MustTransition(statemachine.StepStatus(from), statemachine.StepStatus(to)); err != nil {
			return false, err
		}
	}
	updates := map[string]any{"status": to}
	if to == contract.StatusRunning {
		updates["started_at"] = time.Now()
	}
	if to == contract.StatusSucceeded || to == contract.StatusFailed || to == contract.StatusRolledBack {
		updates["finished_at"] = time.Now()
	}
	q := db.WithContext(ctx).Model(&model.CaseStep{}).Where("id = ?", id)
	if from != "" {
		q = q.Where("status = ?", from)
	}
	res := q.Updates(updates)
	return res.RowsAffected > 0, res.Error
}

// SetStepReport 落环节报告 JSON。
func SetStepReport(ctx context.Context, db *gorm.DB, id uint64, report json.RawMessage) error {
	return db.WithContext(ctx).Model(&model.CaseStep{}).Where("id = ?", id).
		Update("report_json", report).Error
}

// SetStepError 记录环节失败原因并置 failed。
func SetStepError(ctx context.Context, db *gorm.DB, id uint64, msg string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("id = ? AND status IN ?", id, []string{contract.StatusCreated, contract.StatusRunning}).
		Updates(map[string]any{"status": contract.StatusFailed, "error": msg, "finished_at": time.Now()})
	return res.RowsAffected > 0, res.Error
}

// ExpertCapability 专家能力画像（专家调度设计 2026-09-24 阶段三）：按环节聚合的成功率
// 与执行量——调度排序（同域改派/跨域兜底的候选次序）数据源。只做双方言同构的聚合
// （AVG(CASE)），不碰方言时间函数。
type ExpertCapability struct {
	Slug        string  `json:"slug"`
	Runs        int64   `json:"runs"`
	SuccessRate float64 `json:"success_rate"`
}

// ListExpertCapabilities 全专家画像（无数据专家不入列；调用方按缺省序兜底）。
func ListExpertCapabilities(ctx context.Context, db *gorm.DB) ([]ExpertCapability, error) {
	var out []ExpertCapability
	err := db.WithContext(ctx).Raw("SELECT agent_slug AS slug, COUNT(*) AS runs, " +
		"AVG(CASE WHEN status = 'succeeded' THEN 1.0 ELSE 0 END) AS success_rate " +
		"FROM " + model.CaseStep{}.TableName() + " GROUP BY agent_slug").Scan(&out).Error
	return out, err
}
