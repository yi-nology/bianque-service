// 系统级事件统一出口：无会话归属事件的 EmitSystemEvent（落 bq_event + 广播）定义于此。
package service

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"gorm.io/gorm"
)

// 系统级事件统一出口（无会话归属）：InsertEvent 落库拿 bq_event 自增 ID → Broadcast 实时扇出，
// 与会话内事件同一单调游标空间。MCP 池异常、后续平台级审计事件共用，避免各处手写落库时序。
func EmitSystemEvent(ctx context.Context, db *gorm.DB, bus *eventbus.Bus, typ, level string, payload map[string]any) {
	if db == nil {
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	row := model.Event{SessionID: "", Type: typ, Level: level,
		Payload: repo.MustPayload(payload), CreatedAt: time.Now()}
	if err := repo.InsertEvent(ctx, db, &row); err != nil {
		return
	}
	if bus != nil {
		bus.Broadcast(eventbus.Event{
			ID: row.ID, Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
		})
	}
}
