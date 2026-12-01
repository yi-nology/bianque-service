// Approval 聚合数据访问：审批 CRUD/CAS 条件决策/过期与令牌核销/防重提哈希。
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// CreateApproval 插入审批单。
func CreateApproval(ctx context.Context, db *gorm.DB, a *model.Approval) error {
	return db.WithContext(ctx).Create(a).Error
}

// GetApproval 按 approval_id 取审批单。
func GetApproval(ctx context.Context, db *gorm.DB, approvalID string) (*model.Approval, error) {
	return getOr404[model.Approval](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("approval_id = ?", approvalID)
	}, fmt.Sprintf("审批单 %s 不存在", approvalID))
}

// DecideApproval 条件决策（§5.3 并发守卫）：仅 pending 可迁移。
// approve（带 tokenHash）强制未过期——服务层检查与并发窗口双保险，过期单放行是
// deny by default 红线洞（超时定时器重启即丢、Sweep 周期窗口内 pending 行仍在）。
// reject 不签 token，对过期单恒允许（安全方向的显式操作）。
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
	q := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, model.ApprovalPending)
	if tokenHash != "" {
		q = q.Where("expires_at > ?", now)
	}
	res := q.Updates(updates)
	return res.RowsAffected > 0, res.Error
}

// ExpireApproval 条件置过期（timertask 超时任务 / 惰性扫描共用）。
func ExpireApproval(ctx context.Context, db *gorm.DB, approvalID string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, model.ApprovalPending).
		Update("status", model.ApprovalExpired)
	return res.RowsAffected > 0, res.Error
}

// CancelPendingApproval 用户取消待批审批单（会话取消 API 的 waiting_approval 分支）：
// 仅 pending 可取消；返回 false = 已被决策/过期（他方先行）。
func CancelPendingApproval(ctx context.Context, db *gorm.DB, approvalID, by, note string) (bool, error) {
	now := time.Now()
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ?", approvalID, model.ApprovalPending).
		Updates(map[string]any{"status": model.ApprovalCancelled, "decided_by": by, "decision_note": note, "decided_at": now})
	return res.RowsAffected > 0, res.Error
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

// ExpireDueApprovals 扫描全部到期待批单置 expired，返回到期的 approval_id 列表（供事件/唤醒）。
// 单条条件 UPDATE 批量完成（此前逐行 UPDATE 的 N+1，审批堆积时 sweep 周期被放大）；
// 竞态落败者（他方已决策）不会被更新，调用方经 ExpireApproval 复核后自然跳过。
func ExpireDueApprovals(ctx context.Context, db *gorm.DB, now time.Time) ([]string, error) {
	var due []string
	if err := db.WithContext(ctx).Model(&model.Approval{}).
		Where("status = ? AND expires_at <= ?", model.ApprovalPending, now).
		Pluck("approval_id", &due).Error; err != nil {
		return nil, err
	}
	if len(due) == 0 {
		return nil, nil
	}
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id IN ? AND status = ?", due, model.ApprovalPending).
		Update("status", model.ApprovalExpired)
	if res.Error != nil {
		return nil, res.Error
	}
	return due, nil
}

// ConsumeToken 一次性核销执行凭据（哈希匹配 + 未使用），原子条件更新。
func ConsumeToken(ctx context.Context, db *gorm.DB, approvalID, tokenHash string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND decide_token_hash = ? AND status = ? AND token_used_at IS NULL",
			approvalID, tokenHash, model.ApprovalApproved).
		Update("token_used_at", time.Now())
	return res.RowsAffected > 0, res.Error
}

// ListApprovals 审批单列表（审批中心页，新→旧）：status 空 = 全部；limit/offset 分页。
// 复用 bq_approval 的 status 索引，纯读无副作用。行级隔离 = gormx/tenant 谓词
// （批733：creator 列强制注入，用户 ctx 只见己单、admin ctx WithoutScope 见全部），
// 这里不再手挂 creator 过滤——**单一事实源**（此前 `created_by = ?` 手挂与谓词双写，
// 空串 admin 分支语义不变）。
func ListApprovals(ctx context.Context, db *gorm.DB, status, creator string, limit, offset int) ([]model.Approval, error) {
	var out []model.Approval
	err := approvalFilters(db.WithContext(ctx).Model(&model.Approval{}), status).
		Order("id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

// ListApprovalsBySession 会话内全部审批（不分状态，按创建先后升序）。
// 会话首屏快照用它替代「事件回放里抓 approval_requested 再逐条 getApproval」——
// 审批是**关系型事实**（bq_approval.session_id 有索引），不该从事件流重建：
// 长会话的审批事件可能已被保留窗口裁掉（PruneOldEvents），或该单从未产生事件。
// 不设分页：单会话审批量天然有界（一张审批单对应一次待执行危险动作）。
func ListApprovalsBySession(ctx context.Context, db *gorm.DB, sessionID string) ([]model.Approval, error) {
	var out []model.Approval
	err := db.WithContext(ctx).Model(&model.Approval{}).
		Where("session_id = ?", sessionID).
		Order("created_at ASC, id ASC").Find(&out).Error
	return out, err
}

// approvalFilters List/Count 共用的条件过滤（status 空=不过滤；两入口同口径单源）。
// creator 过滤已收编进 tenant 谓词（批733，见 ListApprovals 注释）——参数保留只为
// 调用方签名稳定，不再落 SQL。
func approvalFilters(q *gorm.DB, status string) *gorm.DB {
	if status != "" {
		q = q.Where("status = ?", status)
	}
	return q
}

// CountApprovals 计数：status 空 = 全部总数，非空 = 该状态总数（分页判据）。
// creator 行级隔离由 tenant 谓词承担（同 ListApprovals）。
func CountApprovals(ctx context.Context, db *gorm.DB, status, creator string) (int64, error) {
	var n int64
	err := approvalFilters(db.WithContext(ctx).Model(&model.Approval{}), status).Count(&n).Error
	return n, err
}

// ExistsPlanHash 该案例是否已存在相同方案哈希（防驳回后原样重提）。
func ExistsPlanHash(ctx context.Context, db *gorm.DB, caseID, planHash string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.Approval{}).
		Where("case_id = ? AND plan_hash = ?", caseID, planHash).
		Count(&n).Error
	return n > 0, err
}
