package repo

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 统一副作用队列的仓储原语（方案 §4.2）。全部 nil db / 空参数 no-op：
// 队列是观测与重试面，装配缺失不得把业务主流程拖下水。
//
// 判据面只有一条要记住：**attempts 只计失败**。认领（Claim）、成功（Finish）、
// 延后（Defer）都不动它——方案判据「Later 一万次 ⇒ attempts 仍 0」就是这条，
// 而「认领即累加」是最容易写错的方向（看起来像「执行次数」，实则把被背压
// 按住的正常任务记成失败）。

// EnqueueEffect 入队（幂等）：同 (kind,key) 重入 ⇒ **替换 payload 并立即到期**，
// 行 id 与队列顺序不变、attempts 不清零（重入不是失败，也不是重来）。
func EnqueueEffect(ctx context.Context, db *gorm.DB, kind, key, payload string) error {
	if db == nil || kind == "" || key == "" {
		return nil
	}
	now := time.Now()
	row := model.Effect{Kind: kind, Key: key, Payload: payload, NotBefore: now}
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "kind"}, {Name: "key"}},
		DoUpdates: clause.Assignments(map[string]any{
			"payload": payload, "not_before": now, "updated_at": now,
		}),
	}).Create(&row).Error
}

// ClaimDueEffects 认领 kind 下到期的效果（至多 limit 条）。
//
// 认领 = 把 not_before 推到 now+lease（在途标记），**不动 attempts**。
// CAS 条件是「读到的 not_before 仍到期」——两个 worker（或两个副本）同时读到同一行时
// 只有一个 UPDATE 的 RowsAffected 为 1，另一个空手而归。用「租约到期」而不是
// 「删除认领」：进程崩了，租约过了自然被重认领，不会永久丢单。
func ClaimDueEffects(ctx context.Context, db *gorm.DB, kind string, limit int, lease time.Duration) ([]model.Effect, error) {
	if db == nil || kind == "" || limit <= 0 {
		return nil, nil
	}
	if lease <= 0 {
		lease = 30 * time.Second
	}
	now := time.Now()
	rows, err := DueEffects(ctx, db, kind, limit, now)
	if err != nil {
		return nil, err
	}
	claimed := make([]model.Effect, 0, len(rows))
	for i := range rows {
		ok, cerr := ClaimEffect(ctx, db, rows[i].ID, now, lease)
		if cerr != nil {
			return claimed, cerr
		}
		if ok {
			claimed = append(claimed, rows[i])
		}
	}
	return claimed, nil
}

// DueEffects 读出 kind 下到期的行（**不认领**：只是候选集）。
//
// 单独导出「读」是因为认领的判据在**读与写之间的那个窗口**：两个认领者读到同一行时
// 只能有一个赢。把读和认领揉在一个函数里，这个窗口就只能靠碰运气复现——而靠碰运气
// 的判据会在真出故障时照样绿（本轮变异实测：把 CAS 条件整条删掉，原用例仍然通过，
// 因为它只测到了 SELECT 的过滤条件）。
func DueEffects(ctx context.Context, db *gorm.DB, kind string, limit int, now time.Time) ([]model.Effect, error) {
	if db == nil || kind == "" || limit <= 0 {
		return nil, nil
	}
	var rows []model.Effect
	if err := db.WithContext(ctx).
		Where("kind = ? AND not_before <= ?", kind, now).
		Order("id").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ClaimEffect 认领单行：CAS 条件是「它此刻仍然到期」。赢的人把 not_before 推到
// now+lease（在途标记），输的人空手——**这就是多 worker / 多副本不双发的唯一依据**。
// 用「租约」而不是「删除认领」：进程崩了，租约过期自然被重认领，不会永久丢单。
func ClaimEffect(ctx context.Context, db *gorm.DB, id uint64, now time.Time, lease time.Duration) (bool, error) {
	if db == nil || id == 0 {
		return false, nil
	}
	if lease <= 0 {
		lease = 30 * time.Second
	}
	res := db.WithContext(ctx).Model(&model.Effect{}).
		Where("id = ? AND not_before <= ?", id, now).
		UpdateColumns(map[string]any{"not_before": now.Add(lease), "updated_at": time.Now()})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// FinishEffect 完成即删行：队列只装「还没做完的事」，做完的痕迹在事件面与业务表。
func FinishEffect(ctx context.Context, db *gorm.DB, id uint64) error {
	if db == nil || id == 0 {
		return nil
	}
	return db.WithContext(ctx).Delete(&model.Effect{}, id).Error
}

// FailEffect 记一次失败：attempts+1、写 last_error、按退避推后到期时刻。
func FailEffect(ctx context.Context, db *gorm.DB, id uint64, notBefore time.Time, lastErr string) error {
	if db == nil || id == 0 {
		return nil
	}
	return db.WithContext(ctx).Model(&model.Effect{}).Where("id = ?", id).
		UpdateColumns(map[string]any{
			"attempts":   gorm.Expr("attempts + 1"),
			"not_before": notBefore,
			"last_error": lastErr,
			"updated_at": time.Now(),
		}).Error
}

// DeferEffect 延后但不计失败（handler 返回 effects.Later）：只推 not_before。
// **不写 last_error**——「暂时不能做」不是错误，留一条 last_error 会让人去查一个
// 并不存在的故障。
func DeferEffect(ctx context.Context, db *gorm.DB, id uint64, notBefore time.Time) error {
	if db == nil || id == 0 {
		return nil
	}
	return db.WithContext(ctx).Model(&model.Effect{}).Where("id = ?", id).
		UpdateColumns(map[string]any{"not_before": notBefore, "updated_at": time.Now()}).Error
}

// ParkEffect 死信：重试耗尽的行留在表里（可见）但永不再到期。
func ParkEffect(ctx context.Context, db *gorm.DB, id uint64, lastErr string) error {
	if db == nil || id == 0 {
		return nil
	}
	return db.WithContext(ctx).Model(&model.Effect{}).Where("id = ?", id).
		UpdateColumns(map[string]any{
			"attempts":   gorm.Expr("attempts + 1"),
			"not_before": model.EffectDeadLetter,
			"last_error": lastErr,
			"updated_at": time.Now(),
		}).Error
}

// EffectKindStat 单个 kind 的队列快照（诊断面）。
type EffectKindStat struct {
	Pending     int // 队列里的行数（含在途与死信）
	Due         int // 此刻可执行的行数
	DeadLetter  int // 重试耗尽的行数
	MaxAttempts int // 队列内最大失败次数（0=从未失败）
}

// EffectStats 逐 kind 统计（传入 kind 列表；未出现的 kind 返回零值）。
func EffectStats(ctx context.Context, db *gorm.DB, kinds []string, now time.Time) (map[string]EffectKindStat, error) {
	out := make(map[string]EffectKindStat, len(kinds))
	if db == nil {
		return out, nil
	}
	for _, k := range kinds {
		var stat EffectKindStat
		row := struct {
			Total int
			Due   int
			Dead  int
			Max   int
		}{}
		if err := db.WithContext(ctx).Raw(
			`SELECT COUNT(*) AS total,
			        COALESCE(SUM(CASE WHEN not_before <= ? THEN 1 ELSE 0 END), 0) AS due,
			        COALESCE(SUM(CASE WHEN not_before >= ? THEN 1 ELSE 0 END), 0) AS dead,
			        COALESCE(MAX(attempts), 0) AS max
			   FROM bq_effect WHERE kind = ?`, now, model.EffectDeadLetter, k).Scan(&row).Error; err != nil {
			return out, err
		}
		stat.Pending, stat.Due, stat.DeadLetter, stat.MaxAttempts = row.Total, row.Due, row.Dead, row.Max
		out[k] = stat
	}
	return out, nil
}

// ListDeadLetterEffects 死信行清单（排障 / 运维面）：updated_at 倒序；ids 空=全部，
// limit<=0=不限。
//
// 判据与 EffectStats 的 DeadLetter 同口径（not_before >= 哨兵）：两处口径一旦分叉，
// 就会出现「统计说有 3 条、清单一条也列不出来」——排障时最拖人的正是这种自相矛盾。
func ListDeadLetterEffects(ctx context.Context, db *gorm.DB, ids []uint64, limit int) ([]model.Effect, error) {
	if db == nil {
		return nil, nil
	}
	q := db.WithContext(ctx).Where("not_before >= ?", model.EffectDeadLetter)
	if len(ids) > 0 {
		q = q.Where("id IN ?", ids)
	}
	q = q.Order("updated_at desc")
	if limit > 0 {
		q = q.Limit(limit)
	}
	var rows []model.Effect
	err := q.Find(&rows).Error
	return rows, err
}

// RequeueDeadLetters 人工重放死信：attempts 清零、not_before=now、清空 last_error。
// 返回真正被重置的行数。ids 空=全部死信行。
//
// **只对死信行生效**，这是本函数唯一的安全边界：在途行的 not_before 是租约时刻、
// 退避中的行是退避时刻，两者都远小于哨兵，于是调用方即便错传 id 也不会被重置——
// 重置在途行会让另一副本重复执行，重置退避行会把「等一等再来」变成「立刻轰炸」。
// 「留行不删」的用意正是可以重放：没有这条出口，死信就只是一块墓碑。
func RequeueDeadLetters(ctx context.Context, db *gorm.DB, ids []uint64, now time.Time) (int64, error) {
	if db == nil {
		return 0, nil
	}
	q := db.WithContext(ctx).Model(&model.Effect{}).Where("not_before >= ?", model.EffectDeadLetter)
	if len(ids) > 0 {
		q = q.Where("id IN ?", ids)
	}
	// UpdateColumns 不走钩子，updated_at 必须显式写（与 DeferEffect/ParkEffect 同形）。
	res := q.UpdateColumns(map[string]any{
		"attempts":   0,
		"not_before": now,
		"last_error": "",
		"updated_at": now,
	})
	return res.RowsAffected, res.Error
}
