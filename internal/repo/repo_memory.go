// 分层记忆事实卡数据访问（批次八十，bq_memory_atom）：创建期签名去重、supersede
// 版本链、needs_review 处置与召回查询。晋升规则（去重/矛盾送审）在 service 层，
// 本文件只做存取与事务。
package repo

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/oekit/gormx"
	enc "github.com/oekit/pkg/encoding"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrMemoryAtomNotFound 目标事实卡不存在（管理面 404 语义）。
var ErrMemoryAtomNotFound = errors.New("memory atom not found")

// MemorySignature 创建期去重签名：subject 锚点 + kind + **团队** + 断言规范化
// （压空白+小写）的 sha256。同签名视为同一事实，重复创建幂等保留首任。
//
// # 团队必须进签名（内核 v0.6.0 同一条纪律）
//
// 同一条断言在两个团队下是**两张不同的卡**（各自环境里的事实）。
// 签名不含团队时，唯一索引会让第二个团队的同名事实**建不出来**：
// CreateMemoryAtom 按签名查重后直接返回**别人那张卡**——
// 于是这条事实对**建它的团队不可见**（它在别人的卡里），
// 对**别的团队可见**。那是**内容泄漏**，不是去重。
//
// 内核侧的同一条裁定见 agent-memory v0.6.0 的 types.AtomSignature
// （归属参与签名）。
func MemorySignature(subjectKind, subject, kind, teamID, assertion string) string {
	norm := func(s string) string {
		return strings.ToLower(strings.Join(strings.Fields(s), " "))
	}
	return enc.Sha256(norm(subjectKind) + "|" + norm(subject) + "|" + norm(kind) +
		"|" + norm(teamID) + "|" + norm(assertion))[:48]
}

// CreateMemoryAtom 插入事实卡（签名唯一索引兜底）；同签名已存在 → 幂等返回旧行
// （created=false，不报错）。
func CreateMemoryAtom(ctx context.Context, db *gorm.DB, a *model.MemoryAtom) (*model.MemoryAtom, bool, error) {
	if a.Signature == "" {
		a.Signature = MemorySignature(a.SubjectKind, a.Subject, a.Kind, a.TeamID, a.Assertion)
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
	err := gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		next.Signature = MemorySignature(next.SubjectKind, next.Subject, next.Kind, next.TeamID, next.Assertion)
		if err := tx.Create(next).Error; err != nil {
			return err
		}
		return MarkMemoryAtomSuperseded(ctx, tx, oldID, next.ID, model.MemoryAtomActive)
	})
	if err != nil {
		return nil, err
	}
	return next, nil
}

// MarkMemoryAtomSuperseded 软退役（被继任者推翻）：status 与 superseded_by
// **同一次落库**。
//
// # 为什么要收成 repo 原语（批次五百一十六）
//
// 这条退役语义在本仓有三条生产路径：原子更正（SupersedeMemoryAtom 落新行后把旧行
// 指过去）、管理面（无直接路径，state 迁移走 SetMemoryAtomStatus）、以及
// agent-memory 内核的 Supersede/Deprecate 语义面（memstore 适配器）。此前 memstore
// 自己写 `Updates(map{status, superseded_by})`，与这里逐字同构、实现分裂——
// 状态列的写者因此有两个，`write-owner-check` 只能把它登记成「已知双写债」。
// 收成原语后写者恢复单源。
//
// # fromStatus 非空时是 CAS 守卫
//
// 命中 0 行一律归 ErrMemoryAtomNotFound：调用方无法区分「行不存在」与「状态已不是
// fromStatus」，这两者在业务上的处置相同（弃本次迁移）。memstore 侧传空串——内核
// 的退役调用不带源状态（它的判据是 Active()，已在读侧判过），加守卫会改变内核可用
// 的状态面。
func MarkMemoryAtomSuperseded(ctx context.Context, db *gorm.DB, id, supersededBy uint64, fromStatus string) error {
	q := db.WithContext(ctx).Model(&model.MemoryAtom{}).Where("id = ?", id)
	if fromStatus != "" {
		q = q.Where("status = ?", fromStatus)
	}
	res := q.Updates(map[string]any{
		"status":        model.MemoryAtomSuperseded,
		"superseded_by": supersededBy,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrMemoryAtomNotFound
	}
	return nil
}

// MarkMemoryAtomDeprecated 软退役（人工作废）：status 与退役时刻同一次落库。
//
// at 为零值 ⇒ 不写 updated_at，交给 GORM 的自增时刻（管理面 SetMemoryAtomStatus
// 的历史口径就是 gorm 自己落 updated_at，硬塞一个 time.Now().UTC() 会把这一列
// 的时刻来源从「GORM 本地时刻」静默换成 UTC，同一列出现两种时区口径）。
// 内核的 DeprecateAtom 带**明确**退役时刻（DeprecatedAt），那时才显式写。
//
// 状态列的写者单源理由与 MarkMemoryAtomSuperseded 同款。
func MarkMemoryAtomDeprecated(ctx context.Context, db *gorm.DB, id uint64, fromStatus string, at time.Time) error {
	q := db.WithContext(ctx).Model(&model.MemoryAtom{}).Where("id = ?", id)
	if fromStatus != "" {
		q = q.Where("status = ?", fromStatus)
	}
	// 两张**字面量** map 而不是先拼一个 fields 变量：AST 判据只认字面量，拼进变量会让
	// 这一列在扫描面里变成「认不出」的盲区（--dump 的盲区行会显形），而本列写者单源
	// 正是靠这个判据守的——门禁看不见的写点等于没有约束。
	var res *gorm.DB
	if at.IsZero() {
		res = q.Updates(map[string]any{"status": model.MemoryAtomDeprecated})
	} else {
		res = q.Updates(map[string]any{"status": model.MemoryAtomDeprecated, "updated_at": at})
	}
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrMemoryAtomNotFound
	}
	return nil
}

// ListActiveMemoryAtoms 召回查询（**不带团队过滤**）：global 锚点 + 指定 host/cluster
// 锚点的 active 行（updated_at 新→旧，limit 硬顶防全表；排序与预算裁剪在 service）。
//
// # 用途面（批717 订正：原注释称「管理面如画像重生成」——仓内无管理面调用方）
//
// 管理台列表实际走 ListMemoryAtoms（GET /api/v1/memory/atoms，状态/类型过滤分页）；
// 画像摘要走 ListActiveMemoryAtomsForPageTeam；**进模型/进 prompt 一律 ForTeam**
// （团队分层，否则别队事实进 prompt=泄漏）。本面=召回语义（subject-join+active+
// 排序）的**无团队过滤直查面**——测试/诊断直查召回语义时用；新增管理动作优先
// 复用上面三个已接线面，别再给本面派活。
func ListActiveMemoryAtoms(ctx context.Context, db *gorm.DB, subjectKind, subject string, limit int) ([]model.MemoryAtom, error) {
	return listActiveMemoryAtoms(ctx, db, subjectKind, subject, "", false, limit)
}

// ListActiveMemoryAtomsForTeam 召回查询（**带团队可见性**）：同 ListActiveMemoryAtoms，
// 另加团队条件——teamID 空=只看 global 行；非空=global ∪ 本队。
//
// # 为什么过滤必须在 SQL 里
//
// 后置过滤的话，别队的事实已经占掉了取数配额（limit），
// 于是「该给我的那条」根本没进候选池——症状是「召回变少了」，
// 看着像排序问题，根因在取数。
//
// # 团队语义（与内核 types.Scope 同形）
//
// 空 = 全局可见（人人都该看到）；非空 = 仅同归属可见。
// 本函数额外把「读者无团队」这一态**收紧**成「只看 global」：
// 引擎兼容路径（会话未挂团）与无会话的调用都落这一态——
// 那一态下若放开成「全量」，等于把各队事实发给任何一路调用。
func ListActiveMemoryAtomsForTeam(ctx context.Context, db *gorm.DB, subjectKind, subject,
	teamID string, limit int) ([]model.MemoryAtom, error) {
	return listActiveMemoryAtoms(ctx, db, subjectKind, subject, teamID, true, limit)
}

// ListActiveMemoryAtomsForPageTeam 取**画像生成用**的事实卡（**只该队，不含全局**）。
//
// # 为什么与 ListActiveMemoryAtomsForTeam 口径不同
//
// 那个是**召回面**（读者可见 = 全局 ∪ 本队 ✓）；
// 这个是**画像摘要面**（一页只该讲一页的事 ✓）⇒ 队页只讲本队 ✓
// ⇒ 全局事实归全局页 ✓（与内核「全局页只汇总全局事实」同款 ✓）。
//
// ⚠️ 混用会怎样：队页里塞进全局事实 ⇒ 全局事实被复制到每个队页 ✓
// ⇒ 队页的内容随「本队页 + 全局页」两份出现 ⇒ 重复且边界糊了 ✓。
func ListActiveMemoryAtomsForPageTeam(ctx context.Context, db *gorm.DB, subjectKind, subject,
	teamID string, limit int) ([]model.MemoryAtom, error) {
	limit = ClampLimitFallback(limit)
	var out []model.MemoryAtom
	q := db.WithContext(ctx).Where("status = ?", model.MemoryAtomActive)
	switch subjectKind {
	case model.MemorySubjectHost, model.MemorySubjectCluster:
		q = q.Where("(subject_kind = ? OR (subject_kind = ? AND subject = ?))",
			model.MemorySubjectGlobal, subjectKind, subject)
	default:
		q = q.Where("subject_kind = ?", model.MemorySubjectGlobal)
	}
	q = q.Where("team_id = ?", strings.TrimSpace(teamID))
	if err := q.Order("updated_at DESC").Limit(limit).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// listActiveMemoryAtoms 取数实现（团队过滤可选）。
func listActiveMemoryAtoms(ctx context.Context, db *gorm.DB, subjectKind, subject,
	teamID string, teamFilter bool, limit int) ([]model.MemoryAtom, error) {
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
	if teamFilter {
		if teamID == "" {
			q = q.Where("team_id = ?", "")
		} else {
			q = q.Where("(team_id = ? OR team_id = ?)", "", teamID)
		}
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
//
// teamID 进键 ✓：空=全局页 ✓，非空=本队页 ✓。
func GetSubjectPage(ctx context.Context, db *gorm.DB, subjectKind, subject, teamID string) (*model.MemorySubjectPage, error) {
	return firstOrNil[model.MemorySubjectPage](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("subject_kind = ? AND subject = ? AND team_id = ?", subjectKind, subject, teamID)
	})
}

// ListSubjectPagesForTeams 取一个锚点的可见画像行（全局页 + 指定各队页）。
//
// teamIDs 传空 ⇒ 只取全局页 ✓（读者不属于任何队时看到的就是它 ✓）。
//
// 为什么取「多页」而不是一页：读者可能同时属于多个队 ✓，
// 而每个队各有一页 ✓ ⇒ 可见面就是这几页 ✓
// ⇒ 与事实卡面的可见口径**同款** ✓（全局 + 本队 ✓），
// 两面口径不一致的话，注入面就会漏出或多吃 ✓。
func ListSubjectPagesForTeams(ctx context.Context, db *gorm.DB, subjectKind, subject string,
	teamIDs []string) ([]model.MemorySubjectPage, error) {
	var out []model.MemorySubjectPage
	q := db.WithContext(ctx).Where("subject_kind = ? AND subject = ? AND team_id = ''", subjectKind, subject)
	if len(teamIDs) > 0 {
		ph := make([]string, 0, len(teamIDs))
		args := make([]any, 0, len(teamIDs))
		for _, t := range teamIDs {
			if strings.TrimSpace(t) == "" {
				continue
			}
			ph = append(ph, "?")
			args = append(args, strings.TrimSpace(t))
		}
		if len(ph) > 0 {
			q = q.Or("(subject_kind = ? AND subject = ? AND team_id IN ("+strings.Join(ph, ",")+"))",
				append([]any{subjectKind, subject}, args...)...)
		}
	}
	if err := q.Order("team_id ASC").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// SaveSubjectPage 画像行 upsert（复合主键锚定；UserNotes 由调用方决定保留与否）。
//
// ⚠️ **不能用 db.Save** ✓：GORM 的 Save 靠「主键有没有值」判断 insert/update ✓，
// 而本表的复合主键里有一列是**队** ✓ ⇒ 全局页的 team_id 是**空串** ✓
// ⇒ GORM 认定「主键不全」⇒ 每次都走 INSERT ⇒ 第二次保存就撞
// `UNIQUE constraint failed: ...subject_kind, ...subject, ...team_id` ✓
// ⇒ 症状是「唯一键冲突」，而真因是「upsert 写成了 insert」⇒ 离题很远 ⇒ 难归因 ✓。
//
// ⇒ 这里显式写 upsert ✓（OnConflict 按复合主键冲突则更新列 ✓）。
func SaveSubjectPage(ctx context.Context, db *gorm.DB, page *model.MemorySubjectPage) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "subject_kind"}, {Name: "subject"}, {Name: "team_id"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"content", "user_notes", "mock", "dirty", "generated_at", "updated_at",
		}),
	}).Create(page).Error
}

// MarkSubjectPageDirty 事实卡变更置脏（行不存在时**建占位行**——见下）。
//
// # 为什么改成「不存在就建」而不是静默无操作
//
// 事实卡变了 ⇒ 该队的画像该重生成 ✓；而行不存在 ⇒ 压根不会被重生成循环扫到 ✓
// ⇒ 那一队的画像**永远出不来** ✓（鸡生蛋：没行就不脏、不脏就不生成 ✓）。
//
// ⇒ 所以这里**建占位行** ✓（content 空 ✓、dirty=true ✓）✓
// ⇒ 循环扫到它 ⇒ 按该队事实生成 ✓。
//
// ⚠️ 建行会多出空画像行 ✓（content 空 ⇒ 注入面跳过空内容 ✓ ⇒ 不产噪声 ✓）。
func MarkSubjectPageDirty(ctx context.Context, db *gorm.DB, subjectKind, subject, teamID string) {
	now := time.Now().UTC()
	// ⚠️ 必须带 Model(...) ✓：只给 Where + Updates 的话，GORM 不知道往哪张表写 ✓
	// ⇒ 语句不成立 ✓ ⇒ 而错误被 `_ =` 吞掉 ✓ ⇒ **静默失效** ✓
	// ⇒ 症状是「置脏没生效、页面永远不刷新」✓（离真因很远 ✓）。
	res := db.WithContext(ctx).Model(&model.MemorySubjectPage{}).
		Where("subject_kind = ? AND subject = ? AND team_id = ?", subjectKind, subject, teamID).
		Updates(map[string]any{"dirty": true, "updated_at": now})
	if res.Error != nil || res.RowsAffected == 0 {
		// 没有行 ⇒ 建占位行 ⇒ 让队页能被扫到 ⇒ 首生成 ✓（否则队页永远出不来 ✓）。
		_ = db.WithContext(ctx).Create(&model.MemorySubjectPage{
			SubjectKind: subjectKind, Subject: subject, TeamID: teamID,
			Dirty: true, UpdatedAt: now,
		}).Error
	}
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
