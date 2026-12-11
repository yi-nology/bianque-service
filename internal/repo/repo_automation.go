// Automation 聚合数据访问：定时规则 CRUD/锚点 CAS 续约与完结/运行记录/重叠与相似判据。
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oekit/gormx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CreateAutomation 新建规则。
func CreateAutomation(ctx context.Context, db *gorm.DB, a *model.Automation) error {
	return db.WithContext(ctx).Create(a).Error
}

// GetAutomation 取单条规则（不存在 404）。
func GetAutomation(ctx context.Context, db *gorm.DB, id string) (*model.Automation, error) {
	return getOr404[model.Automation](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("id = ?", id)
	}, fmt.Sprintf("自动化不存在: %s", id))
}

// ListAutomations 全量规则（新建在前：created_at DESC + id DESC 稳定次序）。
func ListAutomations(ctx context.Context, db *gorm.DB) ([]model.Automation, error) {
	var out []model.Automation
	err := db.WithContext(ctx).Order("created_at DESC, id DESC").Find(&out).Error
	return out, err
}

// CountAutomations 规则总数（新建配额判据）。
func CountAutomations(ctx context.Context, db *gorm.DB) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.Automation{}).Count(&n).Error
	return n, err
}

// UpdateAutomationSpec 更新可编辑字段（触发变更由 service 层同步重算 next_run_at）。
// expert_slug / policy_mode 必须随行更新——service 层支持编辑改绑执行专家与执行策略
// 模式，漏列会让 API 返回新值而库中留旧值（改绑静默丢弃：下一拍仍派旧专家；策略模式
// 改回 confirm 却继续无人值守代批，是权限语义走样）。
func UpdateAutomationSpec(ctx context.Context, db *gorm.DB, a *model.Automation) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", a.ID).Updates(map[string]any{
		"title": a.Title, "trigger_type": a.TriggerType, "cron_expr": a.CronExpr,
		"run_at": a.RunAt, "entry": a.Entry, "input": a.Input, "host": a.Host,
		"overlap_policy": a.OverlapPolicy, "max_runs": a.MaxRuns, "next_run_at": a.NextRunAt,
		"expert_slug": a.ExpertSlug, "policy_mode": a.PolicyMode, "schedule_rule": a.ScheduleRule,
		"failure_threshold": a.FailureThreshold, "auto_pause_on_failure": a.AutoPauseOnFailure,
	}).Error
}

// SetAutomationEnabled 启停（行不存在返回 false）。
func SetAutomationEnabled(ctx context.Context, db *gorm.DB, id string, enabled bool) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
		Update("enabled", enabled)
	return res.RowsAffected > 0, res.Error
}

// DeleteAutomation 硬删规则（run 历史保留供追溯）。
func DeleteAutomation(ctx context.Context, db *gorm.DB, id string) (bool, error) {
	res := db.WithContext(ctx).Where("id = ?", id).Delete(&model.Automation{})
	return res.RowsAffected > 0, res.Error
}

// BumpAutomationFired 实跑落账（原子自增防并发丢更新）：run_count+1 + 最近一次结果速览。
func BumpAutomationFired(ctx context.Context, db *gorm.DB, id, sessionID string, lastRunAt time.Time) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).Updates(map[string]any{
		"run_count":       gorm.Expr("run_count + 1"),
		"last_run_at":     lastRunAt,
		"last_session_id": sessionID,
	}).Error
}

// SetAutomationNext 推进下次触发锚点（链式续约落库面）。无条件写——只用于首拍预约/
// 改期重排/重启 re-arm 等调用方「持有写权」的路径；到点续约必须走 AdvanceAutomationNext。
func SetAutomationNext(ctx context.Context, db *gorm.DB, id string, next time.Time) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
		Update("next_run_at", next).Error
}

// withAutomationAnchor 锚点条件更新公共骨架（compare-and-set）：事务内锁定规则行，
// 仅当锚点仍等于本拍持有的 expect（=fire_ts）时才执行 apply 写入。HandleFire 的锚点
// 校验与落库之间存在 check-then-act 窗口（规则恰被改期）——谓词一次闭合：改期后仍在途
// 的旧拍任务在此死亡。sqlite 单写者天然串行；PG 以 SELECT FOR UPDATE 阻塞并发改期到
// 事务提交。锚点按 Unix 秒瞬时比较（免存储表示与时区差异，免存量迁移）。
// 返回 false = 锚点已漂移（规则仍存在）；err = NotFound 等真实错误。
func withAutomationAnchor(ctx context.Context, db *gorm.DB, id string, expect time.Time,
	apply func(tx *gorm.DB) error) (bool, error) {
	applied := false
	err := gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		var a model.Automation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "next_run_at").Where("id = ?", id).First(&a).Error; err != nil {
			return err
		}
		if a.NextRunAt == nil || a.NextRunAt.Unix() != expect.Unix() {
			return nil
		}
		if err := apply(tx); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied, err
}

// AdvanceAutomationNext 锚点条件推进：HandleFire 续约唯一出口（骨架见 withAutomationAnchor），
// 写入新锚点 next，不再覆盖新锚点形成双链。
func AdvanceAutomationNext(ctx context.Context, db *gorm.DB, id string, expect, next time.Time) (bool, error) {
	return withAutomationAnchor(ctx, db, id, expect, func(tx *gorm.DB) error {
		return tx.Model(&model.Automation{}).Where("id = ?", id).
			Update("next_run_at", next).Error
	})
}

// CompleteAutomationIfAnchor 锚点条件完结（run_at / max_runs 的到点分支）：完结同样必须
// 持有锚点——一次性规则在完结落库前被改期时，旧拍的完结不得误杀新排期（规则保持 active）。
func CompleteAutomationIfAnchor(ctx context.Context, db *gorm.DB, id string, expect time.Time) (bool, error) {
	return withAutomationAnchor(ctx, db, id, expect, func(tx *gorm.DB) error {
		return tx.Model(&model.Automation{}).Where("id = ?", id).
			Updates(map[string]any{"status": "completed", "next_run_at": nil}).Error
	})
}

// SetAutomationStatus 规则状态单列写（复活路径：completed → active）。
//
// 为什么进 repo 而不是在服务层直写：bq_automation.status 的写者必须单源，否则
// 「谁能改规则状态」根本没有判据——服务层直写会让状态被改坏时无法回答「哪个包有权改」。
// 本函数是那条单源（docs/write-owners.yaml 的 write-owner 门禁把第二个写者判红，
// 批次五百一十四实测抓到本处服务层直写）。
func SetAutomationStatus(ctx context.Context, db *gorm.DB, id, status string) error {
	return db.WithContext(ctx).Model(&model.Automation{}).
		Where("id = ?", id).
		Update("status", status).Error
}

// ListActiveAutomations 启用且未完结的规则（boot re-arm 数据源）。
func ListActiveAutomations(ctx context.Context, db *gorm.DB) ([]model.Automation, error) {
	var out []model.Automation
	err := db.WithContext(ctx).
		Where("enabled = ? AND status = ?", true, "active").Find(&out).Error
	return out, err
}

// ListDueAutomations 到期未触发规则（扫描兜底数据源）：启用 + active + next_run_at≤now。
func ListDueAutomations(ctx context.Context, db *gorm.DB, now time.Time) ([]model.Automation, error) {
	var out []model.Automation
	err := db.WithContext(ctx).
		Where("enabled = ? AND status = ? AND next_run_at IS NOT NULL AND next_run_at <= ?",
			true, "active", now).
		Order("next_run_at ASC").Find(&out).Error
	return out, err
}

// CreateAutomationRun 登记一拍运行：唯一约束 (automation_id, fire_ts) 裁定唯一 winner——
// 定时任务/扫描兜底/多副本并发触发同一拍时，后到方 created=false。
// 不依赖方言错误翻译：插入失败后复查命中行即为「他方已建」（行为等价且双方言一致）。
func CreateAutomationRun(ctx context.Context, db *gorm.DB, r *model.AutomationRun) (created bool, err error) {
	if err := db.WithContext(ctx).Create(r).Error; err != nil {
		var got model.AutomationRun
		if qerr := db.WithContext(ctx).
			Where("automation_id = ? AND fire_ts = ?", r.AutomationID, r.FireTS).
			First(&got).Error; qerr == nil {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// UpdateAutomationRun 推进 run 终态（created/skipped_overlap/failed_enqueue + 会话/原因）。
func UpdateAutomationRun(ctx context.Context, db *gorm.DB, id uint64, status, sessionID, errMsg string) error {
	return db.WithContext(ctx).Model(&model.AutomationRun{}).Where("id = ?", id).
		Updates(map[string]any{"status": status, "session_id": sessionID, "error": errMsg}).Error
}

// SetAutomationRunTrace 补写 trace（接管老行/旧 schema 升级场景：插入时未带 trace 的行）。
func SetAutomationRunTrace(ctx context.Context, db *gorm.DB, id uint64, traceID string) error {
	return db.WithContext(ctx).Model(&model.AutomationRun{}).Where("id = ?", id).
		Update("trace_id", traceID).Error
}

// PruneAutomationRuns 每规则保留最近 keep 条运行历史（M6，200 条口径）：
// 取 fire_ts 倒序前 keep 个 id，删除规则内其余行。先查后删（不经方言相关子查询），
// 幂等；keep<=0 时回落常量。删除规则时历史保留（追溯）——本函数只按活跃拍调用。
func PruneAutomationRuns(ctx context.Context, db *gorm.DB, automationID string, keep int) error {
	if keep <= 0 {
		keep = model.AutomationRunHistoryKeep
	}
	var keepIDs []uint64
	if err := db.WithContext(ctx).Model(&model.AutomationRun{}).
		Where("automation_id = ?", automationID).
		Order("fire_ts desc, id desc").Limit(keep).Pluck("id", &keepIDs).Error; err != nil {
		return err
	}
	if len(keepIDs) == 0 {
		return nil
	}
	return db.WithContext(ctx).
		Where("automation_id = ? AND id NOT IN ?", automationID, keepIDs).
		Delete(&model.AutomationRun{}).Error
}

// ListAutomationRuns 运行历史分页（新拍在前；回落型钳制对齐 ListAuditEvents）。
func ListAutomationRuns(ctx context.Context, db *gorm.DB, automationID string, limit, offset int) ([]model.AutomationRun, error) {
	limit = ClampLimitFallback(limit)
	offset = ClampOffset(offset)
	var out []model.AutomationRun
	err := db.WithContext(ctx).
		Where("automation_id = ?", automationID).
		Order("id DESC").Limit(limit).Offset(offset).
		Find(&out).Error
	return out, err
}

// ListAutomationRunsGlobal 全局运行簿记（批次一百七十四统一运行视图）：跨规则最近 N 条。
// ids=nil=不过滤（admin 全量）；非空=仅可见规则集（团队作用域在 service 层裁定后传入）。
func ListAutomationRunsGlobal(ctx context.Context, db *gorm.DB, ids []string, limit, offset int) ([]model.AutomationRun, error) {
	limit = ClampLimitFallback(limit)
	offset = ClampOffset(offset)
	var out []model.AutomationRun
	q := db.WithContext(ctx)
	if ids != nil {
		q = q.Where("automation_id IN ?", ids)
	}
	err := q.Order("id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

// ListAutomationRunsSince 执行概览取数：可见规则集在 since 之后的全部拍（含状态/结果，
// 供 service 层内存聚合——逐日跨库日期函数不可移植，行数受每规则 200 条历史上限约束）。
// ids=nil=不过滤（admin 全量）；空切片=无可见规则，直接空集。
func ListAutomationRunsSince(ctx context.Context, db *gorm.DB, ids []string, since time.Time) ([]model.AutomationRun, error) {
	if ids != nil && len(ids) == 0 {
		return nil, nil
	}
	q := db.WithContext(ctx).Where("created_at >= ?", since)
	if ids != nil {
		q = q.Where("automation_id IN ?", ids)
	}
	var out []model.AutomationRun
	err := q.Order("created_at ASC, id ASC").Find(&out).Error
	return out, err
}

// HasLiveRunForAutomation 重叠判据：该自动化仍有一拍关联会话处于未终态。
func HasLiveRunForAutomation(ctx context.Context, db *gorm.DB, automationID string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Raw(`
SELECT COUNT(*) FROM bq_automation_run r
JOIN bq_session s ON s.session_id = r.session_id
WHERE r.automation_id = ? AND r.status = ?
  AND s.status IN (?, ?, ?)`, automationID, model.AutomationRunCreated, model.SessionCreated, model.SessionRunning, model.SessionWaitingApproval).Scan(&n).Error
	return n > 0, err
}

// ExistsSimilarAutomation 是否已有同质的启用中规则（FR-11 建议去重：巡检成功后
// 若同样 输入+入口+目标机 的自动化已存在则不再建议）。host 归一化后精确等值：
// 空≈localhost 的同义只在查询侧本身是 localhost 形态时成立——查询真实主机时不得
// 命中 localhost 规则，否则「同输入但目标机不同」的定时化建议被跨机错杀。
func ExistsSimilarAutomation(ctx context.Context, db *gorm.DB, entry, input, host string) (bool, error) {
	q := db.WithContext(ctx).Model(&model.Automation{}).
		Where("enabled = ? AND status = ? AND entry = ? AND input = ?", true, "active", entry, input)
	if host == "" || host == "localhost" || host == "127.0.0.1" {
		q = q.Where("host IN ?", []string{"", "localhost", "127.0.0.1"})
	} else {
		q = q.Where("host = ?", host)
	}
	var n int64
	err := q.Count(&n).Error
	return n > 0, err
}

// TouchAutomationLastRun 手动触发的速览更新（不消耗 run_count 配额——那只属于排期拍）。
func TouchAutomationLastRun(ctx context.Context, db *gorm.DB, id, sessionID string) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).Updates(map[string]any{
		"last_run_at":     time.Now(),
		"last_session_id": sessionID,
	}).Error
}

// GetAutomationRun 取单拍运行（automation_id + fire_ts 定位；不存在返回 nil, nil）。
func GetAutomationRun(ctx context.Context, db *gorm.DB, automationID string, fireTS int64) (*model.AutomationRun, error) {
	var r model.AutomationRun
	err := db.WithContext(ctx).
		Where("automation_id = ? AND fire_ts = ?", automationID, fireTS).
		First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// GetAutomationForSession 反查会话所属自动化（FR-12 终态推送用）：取最近一拍
// status=created 的 run 关联规则；非自动化会话返回 nil, nil。
func GetAutomationForSession(ctx context.Context, db *gorm.DB, sessionID string) (*model.Automation, error) {
	var a model.Automation
	err := db.WithContext(ctx).
		Where("id = (SELECT automation_id FROM bq_automation_run WHERE session_id = ? AND status = 'created' ORDER BY id DESC LIMIT 1)", sessionID).
		First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// ─── 批608 状态迁移原语（四态生命周期）───
// 全部 CAS 谓词防复活：UPDATE 必须带当前行状态判据(ZCode markDispatched 同款纪律)——
// 一条被静默放宽的声明等于没有声明;bq_automation.status 写者单源(write-owner 门禁,
// 批次五百一十四),四态迁移原语也落在本文件,不新造第二写者。

// TransitionAutomationStatus 规则状态机迁移（status 单源 + enabled 写通 + 锚点可控）。
// enabled 是 status 的兼容读面(to==active ⇒ true,否则 false)——不再各说各话。
// clearNext=true 时清空 next_run_at(pause 路径不再预约下一拍);resume 重锚由调用方
// scheduleNext 落,本函数不动锚点。返回 ok=false 表示 CAS 谓词未命中(当前态非 from,
// 行不被改)。
func TransitionAutomationStatus(ctx context.Context, db *gorm.DB, id, from, to string, clearNext bool) (bool, error) {
	updates := map[string]any{"status": to, "enabled": to == model.AutomationStatusActive}
	if clearNext {
		updates["next_run_at"] = nil
	}
	res := db.WithContext(ctx).Model(&model.Automation{}).
		Where("id = ? AND status = ?", id, from).
		Updates(updates)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// FailAutomationIfActive active→failed 终态迁移(人工留痕;运行期不自动置 failed——
// 韧性重试面已足,自动 failed 会静默停巡检)。lastError 写入前由调用方截断(TruncEllipsis)。
func FailAutomationIfActive(ctx context.Context, db *gorm.DB, id, lastError string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Automation{}).
		Where("id = ? AND status = ?", id, model.AutomationStatusActive).
		Updates(map[string]any{
			"status":      model.AutomationStatusFailed,
			"enabled":     false,
			"next_run_at": nil,
			"last_error":  lastError,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// SetRunOutcomeBySession 会话终态回写该会话名下 outcome 为空的 run 行(FR-12 顺势接线,
// 批608)。幂等:只写 outcome 空行(Where outcome=”),二次调用 0 行不覆盖首写值。
// 返回受影响行数;会话可能对应多条 run(重派),一并回写。
func SetRunOutcomeBySession(ctx context.Context, db *gorm.DB, sessionID, outcome string) (int64, error) {
	res := db.WithContext(ctx).Model(&model.AutomationRun{}).
		Where("session_id = ? AND outcome = ?", sessionID, "").
		Update("outcome", outcome)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// ClearAutomationLastError restart 清失败留痕（failed→active 由 TransitionAutomationStatus
// 负责状态/开关；last_error 单列清,避免 restart 后仍显示旧失败原因）。
func ClearAutomationLastError(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
		Update("last_error", "").Error
}

// UpdateAutomationHealth 写健康游标（批681，扫描单源；恢复=传 0/0 清零）。
func UpdateAutomationHealth(ctx context.Context, db *gorm.DB, id string, streak, notified int) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
		Updates(map[string]any{
			"consecutive_failures":   streak,
			"health_notified_streak": notified,
		}).Error
}

// ListAutomationRunDigests 每条规则最近 limit 条运行摘要（批681 列表健康条）：
// 一条窗口查询取全，避免 N+1；sqlite(>=3.25)/PG 双兼容。id DESC=真实发生顺序
// （手动拍 fire_ts 为负占位，不能按 fire_ts 排）。
func ListAutomationRunDigests(ctx context.Context, db *gorm.DB, ids []string, limit int) (map[string][]model.AutomationRun, error) {
	out := make(map[string][]model.AutomationRun, len(ids))
	if len(ids) == 0 || limit <= 0 {
		return out, nil
	}
	var rows []model.AutomationRun
	err := db.WithContext(ctx).Raw(`
		SELECT * FROM (
			SELECT r.*, ROW_NUMBER() OVER (PARTITION BY automation_id ORDER BY id DESC) AS rn
			FROM bq_automation_run r WHERE automation_id IN ?
		) t WHERE rn <= ? ORDER BY automation_id, id DESC`, ids, limit).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for i := range rows {
		out[rows[i].AutomationID] = append(out[rows[i].AutomationID], rows[i])
	}
	return out, nil
}
