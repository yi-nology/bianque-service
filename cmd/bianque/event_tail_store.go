// event_tail_store.go — kernel Tailer 的存储适配（bq_event → eventbus.Event）。
//
// 骨架在 goagent-kernel/eventbus.Tailer（kernel#166 下沉，批次五百六十九收编）：
// 游标初始化/失败不动游标/append-only 幂等推进等纪律全在上游；本文件只做
// 「行 → Event」的还原（TailStore 契约：转换归实现，本包不改写回读字段）。
package main

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// eventTailStore 把 repo 的读侧函数适配成 eventbus.TailStore。
type eventTailStore struct {
	db *gorm.DB
}

// MaxID 当前权威游标空间的最大 ID（空表 = 0）。
func (s eventTailStore) MaxID(ctx context.Context) (uint64, error) {
	return repo.MaxEventID(ctx, s.db)
}

// ListAfter 列出 id > cursor 的事件（升序、limit 单拍上限）。
func (s eventTailStore) ListAfter(ctx context.Context, cursor uint64, limit int) ([]eventbus.Event, error) {
	rows, err := repo.ListEventsGtID(ctx, s.db, cursor, limit)
	if err != nil {
		return nil, err
	}
	out := make([]eventbus.Event, len(rows))
	for i := range rows {
		e := &rows[i]
		var payload map[string]any
		_ = json.Unmarshal(e.Payload, &payload)
		out[i] = eventbus.Event{
			ID: e.ID, SessionID: e.SessionID, CaseID: e.CaseID, StepID: e.StepID,
			Type: e.Type, Level: e.Level, Payload: payload, OccurredAt: e.CreatedAt,
		}
	}
	return out, nil
}
