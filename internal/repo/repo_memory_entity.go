// 记忆实体数据访问（批次三百五十三，bq_memory_entity / bq_memory_alias）：
// 锚点 (subject_kind, subject) 的归一身份持久化。
//
// # 为什么实体住在 repo 而不是记忆适配层
//
// 适配层（internal/memstore）负责**翻译**（宿主形状 ↔ 内核契约），而实体的
// 身份派生、计数重算、别名读写是**宿主自己的数据面**。翻译层一旦也开始管数据，
// 就出现两个写路径——而两个写路径必然会漂移。
//
// 放在这里还有一条结构性的好处：版本化迁移注册表（internal/repo/migrate.go）
// 就在本包，它要把存量事实卡回填成实体行。若实体逻辑在适配层，repo 依赖适配层
// 而适配层依赖 repo——环。派生与持久化都在 repo，两边都干净。
//
// # 标识为什么是派生的
//
// 实体标识由 (entity_type, canonical_name) 确定性派生，不是数据库自增。记忆要能
// 跨宿主搬家（内核的 .hmpkg 迁移包），自增 ID 到了别的宿主就对不上任何东西；
// 派生的标识处处相等、可重算、幂等 upsert 无「先查后插」的竞态窗口。
//
// 代价是「改名即换实体」——同一台机器改了名字会裂成两个实体。这由别名表收敛
// （名字变、实体不变），而别名表正是为此存在的。
package repo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// memoryEntityIDPrefix 实体标识前缀（人读前缀，便于在日志与库里一眼分辨）。
const memoryEntityIDPrefix = "ent_"

// MemoryEntityID 由锚点派生实体标识（确定性、可重算、跨宿主一致）。
//
// 归一：小写 + 去首尾空白——锚点在写入路径上已经是小写归一过的（见 service 的
// memorySubjectOf 与各写入点），这里再收一次是为了让**直接调本函数**的调用点
// 也拿到同一个值。
func MemoryEntityID(subjectKind, subject string) string {
	sum := sha256.Sum256([]byte(
		strings.ToLower(strings.TrimSpace(subjectKind)) + "\x00" +
			strings.ToLower(strings.TrimSpace(subject))))
	return memoryEntityIDPrefix + hex.EncodeToString(sum[:])[:16]
}

// UpsertMemoryEntity 按锚点 upsert 实体行，并重算活跃事实卡计数。
//
// # 计数为什么是**重算**而不是增量
//
// 内核契约给的是 BumpEntityAtomCount(entityID, delta) 这类增量接口，但增量的
// 漂移不可自愈：漏一次加一次就永远差一，而且**没有任何症状**——数字小一不影响
// 任何功能，只是看板上的数字对不上，等发现时已经错了很久。重算永远正确，
// 代价是一次 count 查询（记忆库规模小，无索引需求）。
//
// 所以本函数接受 delta 吗？不接受——它只做「把该实体的活跃事实卡数算准」。
// 增量语义由调用方在本函数之上表达。
//
// # 规范名与类型是身份，不在这里改
//
// 已存在的实体行只更新计数与时间戳。改了规范名就是换了个实体（派生 ID 也会
// 变），那属于归一面的事（别名收敛），不是本函数的事。
func UpsertMemoryEntity(ctx context.Context, db *gorm.DB, subjectKind, subject string) (*model.MemoryEntity, error) {
	kind := strings.ToLower(strings.TrimSpace(subjectKind))
	name := strings.ToLower(strings.TrimSpace(subject))
	if name == "" {
		return nil, nil // 全局锚点无归属：内核的类型注释写明「无归属时为空串——全局事实是合法记忆」
	}
	id := MemoryEntityID(kind, name)
	now := time.Now().UTC()

	var row model.MemoryEntity
	err := db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	switch {
	case err == nil:
		row.LastPromotedAt = now
		row.UpdatedAt = now
	case errors.Is(err, gorm.ErrRecordNotFound):
		row = model.MemoryEntity{
			ID: id, EntityType: kind, CanonicalName: name,
			CreatedAt: now, LastPromotedAt: now, UpdatedAt: now,
		}
	default:
		return nil, err
	}
	count, err := countActiveMemoryAtoms(ctx, db, kind, name)
	if err != nil {
		return nil, err
	}
	row.AtomCount = count
	if err := db.WithContext(ctx).Save(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// countActiveMemoryAtoms 某锚点下的活跃事实卡数。
func countActiveMemoryAtoms(ctx context.Context, db *gorm.DB, subjectKind, subject string) (int, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.MemoryAtom{}).
		Where("subject_kind = ? AND subject = ? AND status = ?",
			subjectKind, subject, model.MemoryAtomActive).
		Count(&n).Error
	return int(n), err
}

// GetMemoryEntity 按实体标识取行；无 → (nil, nil)。
func GetMemoryEntity(ctx context.Context, db *gorm.DB, id string) (*model.MemoryEntity, error) {
	return firstOrNil[model.MemoryEntity](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("id = ?", id)
	})
}

// GetMemoryEntityByName 按规范名取实体；无 → (nil, nil)。
//
// 与别名表是**两条**路径（内核的 FindEntityByName 契约明确要求两条都走，缺一条
// 就会漏归一）：本函数走规范名，别名由 ListMemoryAliases 覆盖。
func GetMemoryEntityByName(ctx context.Context, db *gorm.DB, subjectKind, name string) (*model.MemoryEntity, error) {
	return firstOrNil[model.MemoryEntity](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("entity_type = ? AND canonical_name = ?",
			strings.ToLower(strings.TrimSpace(subjectKind)), strings.ToLower(strings.TrimSpace(name)))
	})
}

// ListMemoryEntities 列出实体（按类型过滤，类型空=全部），活跃计数多的优先。
func ListMemoryEntities(ctx context.Context, db *gorm.DB, entityType string, limit int) ([]model.MemoryEntity, error) {
	limit = ClampLimitFallback(limit)
	var out []model.MemoryEntity
	q := db.WithContext(ctx).Model(&model.MemoryEntity{})
	if t := strings.ToLower(strings.TrimSpace(entityType)); t != "" {
		q = q.Where("entity_type = ?", t)
	}
	err := q.Order("atom_count DESC, canonical_name ASC").Limit(limit).Find(&out).Error
	return out, err
}

// SaveMemoryAlias 写别名（同 (alias, entity_id) 幂等）。
func SaveMemoryAlias(ctx context.Context, db *gorm.DB, a *model.MemoryAlias) error {
	if a == nil || a.Alias == "" || a.EntityID == "" {
		return nil
	}
	a.Alias = strings.ToLower(strings.TrimSpace(a.Alias))
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	return db.WithContext(ctx).Save(a).Error
}

// ListMemoryAliases 列出某实体的全部别名。
func ListMemoryAliases(ctx context.Context, db *gorm.DB, entityID string) ([]model.MemoryAlias, error) {
	var out []model.MemoryAlias
	err := db.WithContext(ctx).Where("entity_id = ?", entityID).Order("alias ASC").Find(&out).Error
	return out, err
}

// FindMemoryEntityByAlias 按别名字面反查实体标识；无 → ("", nil)。
func FindMemoryEntityByAlias(ctx context.Context, db *gorm.DB, alias string) (string, error) {
	var row model.MemoryAlias
	err := db.WithContext(ctx).Where("alias = ?", strings.ToLower(strings.TrimSpace(alias))).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return row.EntityID, nil
}
