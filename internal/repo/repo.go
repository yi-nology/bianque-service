// Package repo GORM 数据访问（双方言共用：SQLite standalone / PostgreSQL cluster，PHASE1_PLAN §6.0）。
package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/statemachine"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"
)

// notFoundf 构造 404 业务错误（ekit BizError，handler 层 mw.Fail 直接按 HTTPCode 落 404）。
func notFoundf(format string, args ...any) error {
	return ekiterrors.NewNotFoundError("repo: " + fmt.Sprintf(format, args...))
}

// ─── Session ───

// CreateSession 插入会话。
func CreateSession(ctx context.Context, db *gorm.DB, s *model.Session) error {
	return db.WithContext(ctx).Create(s).Error
}

// GetSession 按 session_id 取会话。
func GetSession(ctx context.Context, db *gorm.DB, sessionID string) (*model.Session, error) {
	var s model.Session
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("会话 %s 不存在", sessionID)
	}
	return &s, err
}

// UpdateSessionStatus 条件更新会话状态（from 空 = 不限前置态）。
func UpdateSessionStatus(ctx context.Context, db *gorm.DB, sessionID, from, to string) (bool, error) {
	q := db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID)
	if from != "" {
		q = q.Where("status = ?", from)
	}
	res := q.Update("status", to)
	return res.RowsAffected > 0, res.Error
}

// FinalizeSession 收敛会话终态：报告文本 + 状态迁移单事务落库（crash 落在两写之间不再产生
// "succeeded 却无报告"的中间态）。from 空 = 不限前置态；返回迁移是否命中。
func FinalizeSession(ctx context.Context, db *gorm.DB, sessionID, from, to, report string) (bool, error) {
	var ok bool
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Session{}).
			Where("session_id = ?", sessionID).
			Update("final_report", report).Error; err != nil {
			return err
		}
		q := tx.Model(&model.Session{}).Where("session_id = ?", sessionID)
		if from != "" {
			q = q.Where("status = ?", from)
		}
		res := q.Update("status", to)
		ok = res.RowsAffected > 0
		return res.Error
	})
	return ok, err
}

// SetSessionFinalReport 只写报告文本，不动 status（实弹修复 2026-09-08：
// 原实现顺带硬写 status='succeeded'，导致所有"失败报告"路径把失败会话标成 succeeded，
// 紧随的 running→failed 条件更新 0 行落空——终态语义由调用方 UpdateSessionStatus 显式迁移）。
func SetSessionFinalReport(ctx context.Context, db *gorm.DB, sessionID, report string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("final_report", report).Error
}

// ─── CaseStep ───

// CreateStep 插入环节。
func CreateStep(ctx context.Context, db *gorm.DB, s *model.CaseStep) error {
	return db.WithContext(ctx).Create(s).Error
}

// GetStep 按 ID 取环节。
func GetStep(ctx context.Context, db *gorm.DB, id uint64) (*model.CaseStep, error) {
	var s model.CaseStep
	err := db.WithContext(ctx).First(&s, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("环节 %d 不存在", id)
	}
	return &s, err
}

// ListStepsBySession 会话全部环节（seq 排序）。
func ListStepsBySession(ctx context.Context, db *gorm.DB, sessionID string) ([]model.CaseStep, error) {
	// 唯一调用方是 API 会话详情——report_json 是控制台"本步结果"展示面，其余大字段不取。
	var out []model.CaseStep
	err := db.WithContext(ctx).Model(&model.CaseStep{}).
		Select("id", "agent_slug", "step_type", "status", "error", "report_json").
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
	if to == "running" {
		updates["started_at"] = time.Now()
	}
	if to == "succeeded" || to == "failed" || to == "rolled_back" {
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
		Where("id = ? AND status IN ?", id, []string{"created", "running"}).
		Updates(map[string]any{"status": "failed", "error": msg, "finished_at": time.Now()})
	return res.RowsAffected > 0, res.Error
}

// ─── Approval ───

// CreateApproval 插入审批单。
func CreateApproval(ctx context.Context, db *gorm.DB, a *model.Approval) error {
	return db.WithContext(ctx).Create(a).Error
}

// GetApproval 按 approval_id 取审批单。
func GetApproval(ctx context.Context, db *gorm.DB, approvalID string) (*model.Approval, error) {
	var a model.Approval
	err := db.WithContext(ctx).Where("approval_id = ?", approvalID).First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("审批单 %s 不存在", approvalID)
	}
	return &a, err
}

// DecideApproval 条件决策（§5.3 并发守卫）：仅 pending 可迁移。
// 返回 false = 竞态失败（他方已决策/已过期，调用方回 409）。
func DecideApproval(ctx context.Context, db *gorm.DB, approvalID, status, decidedBy, note, tokenHash string) (bool, error) {
	now := time.Now()
	updates := map[string]any{
		"status":        status,
		"decided_by":    decidedBy,
		"decision_note": note,
		"decided_at":    now,
	}
	if tokenHash != "" {
		updates["decide_token_hash"] = tokenHash
	}
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, "pending").
		Updates(updates)
	return res.RowsAffected > 0, res.Error
}

// ExpireApproval 条件置过期（timertask 超时任务 / 惰性扫描共用）。
func ExpireApproval(ctx context.Context, db *gorm.DB, approvalID string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, "pending").
		Update("status", "expired")
	return res.RowsAffected > 0, res.Error
}

// CancelPendingApproval 用户取消待批审批单（会话取消 API 的 waiting_approval 分支）：
// 仅 pending 可取消；返回 false = 已被决策/过期（他方先行）。
func CancelPendingApproval(ctx context.Context, db *gorm.DB, approvalID, by, note string) (bool, error) {
	now := time.Now()
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, "pending").
		Updates(map[string]any{"status": "cancelled", "decided_by": by, "decision_note": note, "decided_at": now})
	return res.RowsAffected > 0, res.Error
}

// ListSessionsByStatus 按状态列会话（审批中断恢复扫描用）。
func ListSessionsByStatus(ctx context.Context, db *gorm.DB, status string, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).Where("status = ?", status).Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListRunningSessions 本副本职责范围内的 running 会话（恢复扫描用；owner 空 = 未认领/孤儿）。
func ListRunningSessions(ctx context.Context, db *gorm.DB, owner string, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).
		Where("status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", "running", owner).
		Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// LastEventAt 会话最近一条事件时间（无事件返回零值）。恢复扫描以事件静默判"编排已死"：
// 活跃编排即便长步骤期间无状态写入，reasoning/tool_call/执行进度事件也在持续产生。
// 用 NullTime 承接 NULL——双方言安全（PG 无 '0000-00-00' 字面量，硬编码哨兵日期会在
// cluster 模式直接报错）。
func LastEventAt(ctx context.Context, db *gorm.DB, sessionID string) (time.Time, error) {
	var last sql.NullTime
	err := db.WithContext(ctx).Model(&model.Event{}).
		Select("MAX(created_at)").
		Where("session_id = ?", sessionID).Scan(&last).Error
	if err != nil || !last.Valid {
		return time.Time{}, err
	}
	return last.Time, nil
}

// LatestApprovalForSession 会话最近一张审批单（无单据返回 404 业务错误）。
func LatestApprovalForSession(ctx context.Context, db *gorm.DB, sessionID string) (*model.Approval, error) {
	var a model.Approval
	err := db.WithContext(ctx).Where("session_id = ?", sessionID).
		Order("id DESC").First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFoundf("会话 %s 暂无审批单", sessionID)
	}
	return &a, err
}

// ExpireDueApprovals 扫描全部到期待批单置 expired，返回被撤销的 approval_id 列表（供事件/唤醒）。
func ExpireDueApprovals(ctx context.Context, db *gorm.DB, now time.Time) ([]string, error) {
	var due []model.Approval
	if err := db.WithContext(ctx).
		Where("status = ? AND expires_at <= ?", "pending", now).
		Find(&due).Error; err != nil {
		return nil, err
	}
	var ids []string
	for _, a := range due {
		ok, err := ExpireApproval(ctx, db, a.ApprovalID)
		if err == nil && ok {
			ids = append(ids, a.ApprovalID)
		}
	}
	return ids, nil
}

// ConsumeToken 一次性核销执行凭据（哈希匹配 + 未使用），原子条件更新。
func ConsumeToken(ctx context.Context, db *gorm.DB, approvalID, tokenHash string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND decide_token_hash = ? AND status = ? AND token_used_at IS NULL",
			approvalID, tokenHash, "approved").
		Update("token_used_at", time.Now())
	return res.RowsAffected > 0, res.Error
}

// ExistsPlanHash 该案例是否已存在相同方案哈希（防驳回后原样重提）。
func ExistsPlanHash(ctx context.Context, db *gorm.DB, caseID, planHash string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.Approval{}).
		Where("case_id = ? AND plan_hash = ?", caseID, planHash).
		Count(&n).Error
	return n > 0, err
}

// ─── Event（append-only：只 INSERT，不提供任何 UPDATE 路径） ───

// InsertEvent 落一条审计事件。
func InsertEvent(ctx context.Context, db *gorm.DB, e *model.Event) error {
	return db.WithContext(ctx).Create(e).Error
}

// ListEvents 会话事件（SSE 断线续看按 afterID）。
func ListEvents(ctx context.Context, db *gorm.DB, sessionID string, afterID uint64, limit int) ([]model.Event, error) {
	var out []model.Event
	q := db.WithContext(ctx).Where("session_id = ?", sessionID)
	if afterID > 0 {
		q = q.Where("id > ?", afterID)
	}
	err := q.Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ClaimPendingSessions 认领待编排会话（worker 拉起语义，PHASE3_PLAN WP-C1）：
// SELECT created 且未认领/本副本认领 的会话 → 条件 UPDATE 打 owner 标记。
// 方言中立：先 SELECT 后逐行条件 UPDATE（SQLite/PG 同语义），HandleTask 的
// created→running 条件迁移再兜底一次。认领的会话由调用方编排。
func ClaimPendingSessions(ctx context.Context, db *gorm.DB, owner string, limit int) ([]model.Session, error) {
	var candidates []model.Session
	if err := db.WithContext(ctx).
		Where("status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", "created", owner).
		Order("id ASC").Limit(limit).Find(&candidates).Error; err != nil {
		return nil, err
	}
	var claimed []model.Session
	for _, s := range candidates {
		res := db.WithContext(ctx).Model(&model.Session{}).
			Where("id = ? AND status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", s.ID, "created", owner).
			Update("owner", owner)
		if res.Error == nil && res.RowsAffected > 0 {
			s.Owner = owner
			claimed = append(claimed, s)
		}
	}
	return claimed, nil
}

// SessionSummary 会话列表 API 的摘要投影——仅 4 列，避免拖 final_report/pending_input 大字段。
type SessionSummary struct {
	SessionID string `json:"session_id"`
	CaseID    string `json:"case_id"`
	Status    string `json:"status"`
	Title     string `json:"title"`
}

// ListSessionSummaries 最近 limit 条会话摘要（新→旧）。
func ListSessionSummaries(ctx context.Context, db *gorm.DB, limit int) ([]SessionSummary, error) {
	var out []SessionSummary
	err := db.WithContext(ctx).Model(&model.Session{}).
		Select("session_id", "case_id", "status", "title").
		Order("id DESC").Limit(limit).
		Find(&out).Error
	return out, err
}

// ─── 辅助 ───

// MustPayload 任意值转 JSON（失败回退为字符串值），事件载荷兜底。
func MustPayload(v any) json.RawMessage {
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	data, err := json.Marshal(v)
	if err != nil {
		data, _ = json.Marshal(map[string]string{"error": fmt.Sprintf("marshal payload: %v", err)})
	}
	return data
}
