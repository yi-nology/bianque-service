package repo

// 实例心跳租约（批次一百三十三）：副本存活面的持久化。写侧=每副本后台周期打点，
// 读侧=RecoverInterrupted 判定他副本存活（owner 心跳新鲜 → 名下 running 会话免检；
// 租约过期 → 不等事件静默快速回收；无心跳行 → 存量副本回落事件静默判定）。
// 与 bq_event 静默近似存活的区别：心跳是主动租约，长步骤（大 LLM 调用/慢工具）期间
// 无事件也持续续约，误收窗口从「静默阈值」收窄到「租约 TTL」。

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// BeatInstance 心跳打点：upsert 本副本 last_beat（幂等；双方言同构）。
func BeatInstance(ctx context.Context, db *gorm.DB, instanceID string, now time.Time) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "instance_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"last_beat"}),
	}).Create(&model.InstanceHeartbeat{InstanceID: instanceID, LastBeat: now}).Error
}

// ListInstanceBeats 全量心跳行（行数=副本数，量级极小；无行=存量副本未打点，
// 调用方按回落语义处理）。instanceID → last_beat。
func ListInstanceBeats(ctx context.Context, db *gorm.DB) (map[string]time.Time, error) {
	var rows []model.InstanceHeartbeat
	if err := db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.InstanceID] = r.LastBeat
	}
	return out, nil
}
