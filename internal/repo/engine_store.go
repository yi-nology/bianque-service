package repo

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"github.com/oekit/pkg/errors"

	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// EngineSnapshotStore 会话快照存储（kernel checkpoint.StoreCAS 契约的 GORM 实现，
// 批714）。判据在 kernel（Seq 单调/CAS 拒陈旧），本实现落形状：
//
//   - SaveIfNewer = 条件更新（UPDATE ... WHERE seq < ?）+ 无行时 INSERT；
//     并发首写竞态由唯一键兜（撞键方重走条件更新 → 判陈旧）；
//   - Load 无记录 ⇒ checkpoint.ErrNotFound；
//   - Seq==0 一律 ErrStaleSeq（kernel v0.33.0 契约）。
//
// 双方言：SQLite 单写者 + PG 行锁两条路径语义同形（条件更新的原子性在 SQL 层）。
type EngineSnapshotStore struct{ db *gorm.DB }

// EngineEventStore 引擎事件存储（kernel eventbus.Store 契约的 GORM 实现，批714）：
// Insert 语义同 INSERT ... RETURNING id（全局自增游标，GORM Create 回填主键）；
// error/panic 不留半行（GORM 单语句事务保证）。
type EngineEventStore struct{ db *gorm.DB }

func NewEngineSnapshotStore(db *gorm.DB) *EngineSnapshotStore { return &EngineSnapshotStore{db: db} }
func NewEngineEventStore(db *gorm.DB) *EngineEventStore       { return &EngineEventStore{db: db} }

// SaveIfNewer kernel StoreCAS 契约：仅当已持久化序号严格小于 s.Seq 才写入。
func (s *EngineSnapshotStore) SaveIfNewer(ctx context.Context, snap checkpoint.Snapshot) error {
	if snap.Seq == 0 {
		return checkpoint.ErrStaleSeq
	}
	done, _ := json.Marshal(snap.Done)
	fields, _ := json.Marshal(snap.Fields)
	for attempt := 0; attempt < 2; attempt++ {
		res := s.db.WithContext(ctx).Model(&model.EngineSnapshot{}).
			Where("run_id = ? AND seq < ?", snap.RunID, snap.Seq).
			Updates(map[string]any{
				"seq": snap.Seq, "status": snap.Status,
				"done": string(done), "fields": string(fields),
				"updated_at": time.Now(),
			})
		if res.Error != nil {
			return errors.Wrap(res.Error, "engine snapshot 更新失败", "run_id", snap.RunID)
		}
		if res.RowsAffected > 0 {
			return nil
		}
		// 无行被更新：无记录 → INSERT；有记录但 seq 不小于新值 → ErrStaleSeq。
		var cnt int64
		if err := s.db.WithContext(ctx).Model(&model.EngineSnapshot{}).
			Where("run_id = ?", snap.RunID).Count(&cnt).Error; err != nil {
			return errors.Wrap(err, "engine snapshot 计数失败", "run_id", snap.RunID)
		}
		if cnt == 0 {
			err := s.db.WithContext(ctx).Create(&model.EngineSnapshot{
				RunID: snap.RunID, Seq: snap.Seq, Status: snap.Status,
				Done:      string(done),
				Fields:    string(fields),
				UpdatedAt: time.Now(),
			}).Error
			if err == nil {
				return nil
			}
			// 并发首写竞态（唯一键撞键）：下轮重走条件更新判陈旧。
			continue
		}
		return checkpoint.ErrStaleSeq
	}
	return checkpoint.ErrStaleSeq
}

// Load kernel StoreCAS 契约：无记录 ⇒ ErrNotFound（不得返回零值,nil）。
func (s *EngineSnapshotStore) Load(ctx context.Context, runID string) (checkpoint.Snapshot, error) {
	var row model.EngineSnapshot
	err := s.db.WithContext(ctx).Where("run_id = ?", runID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return checkpoint.Snapshot{}, checkpoint.ErrNotFound
	}
	if err != nil {
		return checkpoint.Snapshot{}, errors.Wrap(err, "engine snapshot 读取失败", "run_id", runID)
	}
	var done []string
	_ = json.Unmarshal([]byte(row.Done), &done)
	var fields map[string]string
	_ = json.Unmarshal([]byte(row.Fields), &fields)
	return checkpoint.Snapshot{
		RunID: row.RunID, Seq: row.Seq, Status: row.Status,
		Done: done, Fields: fields,
	}, nil
}

// Insert kernel eventbus.Store 契约：落一条事件并回填权威游标（自增 ID）。
func (s *EngineEventStore) Insert(ctx context.Context, ev eventbus.Event) (uint64, error) {
	payload, _ := json.Marshal(ev.Payload)
	row := model.EngineEvent{
		SessionID: ev.SessionID, CaseID: ev.CaseID, StepID: ev.StepID,
		Type: ev.Type, Level: ev.Level, Payload: string(payload),
		OccurredAt: ev.OccurredAt,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return 0, errors.Wrap(err, "engine event 写入失败", "session", ev.SessionID)
	}
	return row.ID, nil
}
