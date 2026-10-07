// 分层记忆事实卡数据访问（批次八十，bq_memory_atom）：创建期签名去重、supersede
// 版本链、needs_review 处置与召回查询。晋升规则（去重/矛盾送审）在 service 层，
// 本文件只做存取与事务。
package repo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// ErrMemoryAtomNotFound 目标事实卡不存在（管理面 404 语义）。
var ErrMemoryAtomNotFound = errors.New("memory atom not found")

// MemorySignature 创建期去重签名：subject 锚点 + kind + 断言规范化（压空白+小写）
// 的 sha256。同签名视为同一事实，重复创建幂等保留首任。
func MemorySignature(subjectKind, subject, kind, assertion string) string {
	norm := func(s string) string {
		return strings.ToLower(strings.Join(strings.Fields(s), " "))
	}
	h := sha256.Sum256([]byte(norm(subjectKind) + "|" + norm(subject) + "|" + norm(kind) + "|" + norm(assertion)))
	return hex.EncodeToString(h[:])[:48]
}

// CreateMemoryAtom 插入事实卡（签名唯一索引兜底）；同签名已存在 → 幂等返回旧行
// （created=false，不报错）。
func CreateMemoryAtom(ctx context.Context, db *gorm.DB, a *model.MemoryAtom) (*model.MemoryAtom, bool, error) {
	if a.Signature == "" {
		a.Signature = MemorySignature(a.SubjectKind, a.Subject, a.Kind, a.Assertion)
	}
	var dup model.MemoryAtom
	err := db.WithContext(ctx).Where("signature = ?", a.Signature).First(&dup).Error
	if err == nil {
		return &dup, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}
	if err := db.WithContext(ctx).Create(a).Error; err != nil {
		return nil, false, err
	}
	return a, true, nil
}

// SupersedeMemoryAtom 原子更正：新行落库为 active，旧行置 superseded 并指回新行
// （append-only 版本链，旧行内容不动）。
func SupersedeMemoryAtom(ctx context.Context, db *gorm.DB, oldID uint64, next *model.MemoryAtom) (*model.MemoryAtom, error) {
	var old model.MemoryAtom
	if err := db.WithContext(ctx).First(&old, "id = ?", oldID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMemoryAtomNotFound
		}
		return nil, err
	}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		next.Signature = MemorySignature(next.SubjectKind, next.Subject, next.Kind, next.Assertion)
		if err := tx.Create(next).Error; err != nil {
			return err
		}
		res := tx.Model(&model.MemoryAtom{}).
			Where("id = ? AND status = ?", oldID, model.MemoryAtomActive).
			Updates(map[string]any{"status": model.MemoryAtomSuperseded, "superseded_by": next.ID})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrMemoryAtomNotFound // 并发下旧行已非 active，弃更正
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return next, nil
}

// ListActiveMemoryAtoms 召回查询：global 锚点 + 指定 host/cluster 锚点的 active 行
// （updated_at 新→旧，limit 硬顶防全表；排序与预算裁剪在 service）。
func ListActiveMemoryAtoms(ctx context.Context, db *gorm.DB, subjectKind, subject string, limit int) ([]model.MemoryAtom, error) {
	limit = ClampLimitFallback(limit)
	var out []model.MemoryAtom
	q := db.WithContext(ctx).Where("status = ?", model.MemoryAtomActive)
	switch subjectKind {
	case model.MemorySubjectHost, model.MemorySubjectCluster:
		q = q.Where("(subject_kind = ? OR (subject_kind = ? AND subject = ?))",
			model.MemorySubjectGlobal, subjectKind, subject)
	default: // global / 未指定：只看全局锚点
		q = q.Where("subject_kind = ?", model.MemorySubjectGlobal)
	}
	err := q.Order("updated_at DESC").Limit(limit).Find(&out).Error
	return out, err
}

// ListMemoryAtoms 管理列表：status/subject 过滤（status 空=全部），id 新→旧分页。
func ListMemoryAtoms(ctx context.Context, db *gorm.DB, status, subjectKind, subject string, limit, offset int) ([]model.MemoryAtom, int64, error) {
	limit = ClampLimitFallback(limit)
	if offset < 0 {
		offset = 0
	}
	scope := func(q *gorm.DB) *gorm.DB {
		if status != "" {
			q = q.Where("status = ?", status)
		}
		if subjectKind != "" {
			q = q.Where("subject_kind = ?", subjectKind)
		}
		if subject != "" {
			q = q.Where("subject = ?", subject)
		}
		return q
	}
	var total int64
	if err := db.WithContext(ctx).Model(&model.MemoryAtom{}).Scopes(scope).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []model.MemoryAtom
	err := db.WithContext(ctx).Model(&model.MemoryAtom{}).Scopes(scope).
		Order("id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, total, err
}

// GetMemoryAtom 单行；无 → (nil, nil)。
func GetMemoryAtom(ctx context.Context, db *gorm.DB, id uint64) (*model.MemoryAtom, error) {
	return firstOrNil[model.MemoryAtom](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("id = ?", id)
	})
}

// SetMemoryAtomStatus 状态迁移（deprecated 作废 / needs_review→active 确认 /
// needs_review→deprecated 驳回）。CAS 守卫 fromStatus 非空时生效。
func SetMemoryAtomStatus(ctx context.Context, db *gorm.DB, id uint64, fromStatus, toStatus string) error {
	q := db.WithContext(ctx).Model(&model.MemoryAtom{}).Where("id = ?", id)
	if fromStatus != "" {
		q = q.Where("status = ?", fromStatus)
	}
	res := q.Update("status", toStatus)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrMemoryAtomNotFound
	}
	return nil
}

// SimilarActiveMemoryAtoms 同锚点同 kind 的 active 行（矛盾检测的候选集；相似度
// 判定在 service 的 Jaccard）。
func SimilarActiveMemoryAtoms(ctx context.Context, db *gorm.DB, subjectKind, subject, kind string) ([]model.MemoryAtom, error) {
	var out []model.MemoryAtom
	err := db.WithContext(ctx).Where("status = ? AND subject_kind = ? AND subject = ? AND kind = ?",
		model.MemoryAtomActive, subjectKind, subject, kind).
		Order("updated_at DESC").Limit(50).Find(&out).Error
	return out, err
}

// BumpMemoryHits 召回命中计数（best-effort，失败不上抛语义由调用方定）。
func BumpMemoryHits(ctx context.Context, db *gorm.DB, ids []uint64) {
	if len(ids) == 0 {
		return
	}
	_ = db.WithContext(ctx).Model(&model.MemoryAtom{}).Where("id IN ?", ids).
		UpdateColumn("hits", gorm.Expr("hits + 1")).Error
}

// MemorySubjectRow subject 聚合（管理面分组视图）。
type MemorySubjectRow struct {
	SubjectKind string `json:"subject_kind"`
	Subject     string `json:"subject"`
	Active      int64  `json:"active"`
	NeedsReview int64  `json:"needs_review"`
	Total       int64  `json:"total"`
	UpdatedAt   string `json:"updated_at"`
}

// ListMemorySubjects 按锚点聚合（active 降序，供记忆档案页分组卡）。
func ListMemorySubjects(ctx context.Context, db *gorm.DB, limit int) ([]MemorySubjectRow, error) {
	limit = ClampLimitFallback(limit)
	var out []MemorySubjectRow
	err := db.WithContext(ctx).Model(&model.MemoryAtom{}).
		Select("subject_kind, subject, " +
			"SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END) AS active, " +
			"SUM(CASE WHEN status = 'needs_review' THEN 1 ELSE 0 END) AS needs_review, " +
			"COUNT(*) AS total, MAX(updated_at) AS updated_at").
		Group("subject_kind, subject").
		Order("active DESC, MAX(updated_at) DESC").
		Limit(limit).Find(&out).Error
	return out, err
}

// ── 患者画像页（批次八十一，bq_memory_subject_page）──

// GetSubjectPage 取锚点画像行；无 → (nil, nil)。
func GetSubjectPage(ctx context.Context, db *gorm.DB, subjectKind, subject string) (*model.MemorySubjectPage, error) {
	return firstOrNil[model.MemorySubjectPage](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("subject_kind = ? AND subject = ?", subjectKind, subject)
	})
}

// SaveSubjectPage 画像行 upsert（复合主键锚定；UserNotes 由调用方决定保留与否）。
func SaveSubjectPage(ctx context.Context, db *gorm.DB, page *model.MemorySubjectPage) error {
	return db.WithContext(ctx).Save(page).Error
}

// MarkSubjectPageDirty 事实卡变更置脏（行不存在时静默无操作——首张画像生成时
// 自然覆盖最新事实卡，无需预建占位行）。
func MarkSubjectPageDirty(ctx context.Context, db *gorm.DB, subjectKind, subject string) {
	_ = db.WithContext(ctx).Model(&model.MemorySubjectPage{}).
		Where("subject_kind = ? AND subject = ?", subjectKind, subject).
		Update("dirty", true).Error
}

// ListDirtySubjectPages 自动重生成扫描（批次二百二十）：置脏的画像行，limit 限
// 每轮扫描预算。零值 generated_at（备注先行占位行）不在此过滤——gorm 落 sqlite
// 的零值 time 不保证为 NULL，由调用方 IsZero 兜底。
func ListDirtySubjectPages(ctx context.Context, db *gorm.DB, limit int) ([]model.MemorySubjectPage, error) {
	limit = ClampLimitFallback(limit)
	var out []model.MemorySubjectPage
	err := db.WithContext(ctx).
		Where("dirty = ?", true).
		Order("generated_at ASC").Limit(limit).Find(&out).Error
	return out, err
}
