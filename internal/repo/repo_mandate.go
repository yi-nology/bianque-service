// repo_mandate 授权快照的数据访问（批次五百二十六，方案 §3.3）。
//
// **本文件刻意没有 UpdateMandate**：快照不可变，能改授权的只有三件事——接单创建
// （GrantMandate）、人撤销、重校验失败吊销（后两者都是 RevokeMandate）。少一个
// 通用更新口，就少一处「顺手把范围改大」的机会；这不靠注释约束，靠的是没有那个函数。
package repo

import (
	"context"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// GrantMandate 立一条授权快照。
//
// 同一 subject 重复立会被唯一索引拒绝（返回错误，不静默覆盖）：扩大范围必须是
// 新会话/新工单，而不是原地改写既有授权的历史。
func GrantMandate(ctx context.Context, db *gorm.DB, m *model.Mandate) error {
	if db == nil || m == nil {
		return nil
	}
	if m.GrantedAt.IsZero() {
		m.GrantedAt = time.Now()
	}
	return db.WithContext(ctx).Create(m).Error
}

// GetMandate 取快照。没有行返回 (nil, nil)——「没有快照」是正常状态（存量会话、
// 非接单入口），不是错误；把它做成 err 会逼调用方用错误文本判定。
func GetMandate(ctx context.Context, db *gorm.DB, subjectKind, subjectID string) (*model.Mandate, error) {
	if db == nil || subjectID == "" {
		return nil, nil
	}
	var out model.Mandate
	err := db.WithContext(ctx).
		Where("subject_kind = ? AND subject_id = ?", subjectKind, subjectID).
		Take(&out).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeMandate 吊销（只写 revoked_at / revoke_reason 两列）。
//
// 返回 false = 已吊销（幂等，不覆盖首次吊销时刻与原因：那是历史事实）。
// 用 UpdateColumns 而不是 Save：后者会把整个结构体写回去，等于给「顺手改授权范围」
// 留了一道门。
func RevokeMandate(ctx context.Context, db *gorm.DB, subjectKind, subjectID, reason string, at time.Time) (bool, error) {
	if db == nil || subjectID == "" {
		return false, nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	res := db.WithContext(ctx).Model(&model.Mandate{}).
		Where("subject_kind = ? AND subject_id = ?", subjectKind, subjectID).
		Where("revoked_at IS NULL").
		UpdateColumns(map[string]any{"revoked_at": at, "revoke_reason": reason})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// MandateStats 诊断面：快照总数 / 已吊销数 / 未吊销但策略版本落后当前版本数。
//
// 「落后」不等于「失效」——真正失效要看它依赖的面有没有变（mandate.Recheck）。
// 这里只给一个上界信号：连版本都对不上的，才是「可能需要重校验」的候选。
func MandateStats(ctx context.Context, db *gorm.DB, current string) (total, revoked, stale int64, err error) {
	if db == nil {
		return 0, 0, 0, nil
	}
	base := func() *gorm.DB { return db.WithContext(ctx).Model(&model.Mandate{}) }
	if err = base().Count(&total).Error; err != nil {
		return 0, 0, 0, err
	}
	if err = base().Where("revoked_at IS NOT NULL").Count(&revoked).Error; err != nil {
		return 0, 0, 0, err
	}
	q := base().Where("revoked_at IS NULL")
	if current != "" {
		q = q.Where("policy_version <> '' AND policy_version <> ?", current)
	} else {
		// 没有当前版本时不能把「没有可比的版本」算成落后（那会是假的告警）。
		q = q.Where("1 = 0")
	}
	if err = q.Count(&stale).Error; err != nil {
		return 0, 0, 0, err
	}
	return total, revoked, stale, nil
}

// ListStaleMandates 未吊销且策略版本落后当前的快照（重校验候选）。
//
// 为什么要列出来而不是只在 SQL 里数：**落后 ≠ 失效**。真正失效取决于该快照依赖的面
// 有没有变（mandate.Recheck 按面比）。在 SQL 里凑这个判据 = 把判定抄第二遍，也就是
// 两个事实源；这里只做「候选筛选」，判定留给那一个判据实现。
func ListStaleMandates(ctx context.Context, db *gorm.DB, current string, limit int) ([]model.Mandate, error) {
	if db == nil || current == "" {
		return nil, nil
	}
	limit = clampLimitDefault(limit, 200)
	var out []model.Mandate
	err := db.WithContext(ctx).
		Where("revoked_at IS NULL").
		Where("policy_version <> '' AND policy_version <> ?", current).
		Order("id").Limit(limit).Find(&out).Error
	return out, err
}
