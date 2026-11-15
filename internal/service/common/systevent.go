// 系统级事件统一出口：PublishEvent 服务侧事件发布唯一出口（批次二十七收敛，此前
// 散布 8 份手写拷贝）+ 无会话归属事件的 EmitSystemEvent 薄封装。
package common

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/redact"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/guardx/logredact"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/pii"
	"gorm.io/gorm"
)

// PublishEvent 服务侧事件发布唯一出口：载荷脱敏 → 同步落库 bq_event 拿自增 ID（SSE
// 游标唯一单调空间）→ 广播实时面。落库失败放弃广播（宁可 SSE 少一帧，不伪造游标 ID），
// onDrop 非 nil 时回调告警、nil 为静默降级（审计广播失败不影响调用方主语义）。
// ctx 用 detached 短超时：发布不得随调用方请求 ctx 取消而丢审计（与 scheduler.pub 同
// 语义；automation/chain 审计原用请求 ctx，请求取消会连坐丢留痕——批次二十七 §3 收敛）。
// 返回 false = 落库失败未广播（需要据此中断调用方流程的场景，如定时化建议）。
func PublishEvent(db *gorm.DB, bus *eventbus.Bus, sessionID, caseID string, stepID *uint64,
	typ, level string, payload map[string]any, onDrop func(error)) bool {
	if db == nil {
		return false
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	// 键名面脱敏（2026-10-23 安全评测 P1）：本出口此前**只有值模式**一层——
	// 而 logredact.RedactValue 对 map 只递归**值**、**不看键名**（裸值
	// {"password":"p@ssw0rd"} 的值匹配不上任何值模式 ⇒ 明文落库 + 广播）。
	// 引擎侧出口（scheduler/publish）有这一层、审计链与 webhook 快照也有，
	// 只有服务侧事件出口漏了 ⇒ 补齐（同参同掩码字面量，规则单源在 internal/redact）。
	// 键名面判定内核单源 = guardx/logredact.RedactValueOpts（guardx#176 收编，批次五百六十九）：
	// KeyMatchExact = 收窄模式（内置词表退出），词元集仍由本仓 internal/redact 提供
	// （事件面「精确匹配、不碰计量字段」的产品口径不变）；Mask 可配。
	payload, _ = logredact.RedactValueOpts(payload, logredact.ValueOptions{
		IsCredentialKey: redact.ExactKey, KeyMode: logredact.KeyMatchExact, Mask: "****",
	}).(map[string]any)
	// PII 价值面（批次二百七十八）：手机号/身份证价值模式打码。注意 dialogueHistory
	// 以 user_input 事件重建历史——历史轮重建文本为打码后形态（当轮输入原文直达
	// LLM 不经此出口，仅留存面收敛），scheduler.pub 同语义。
	// 面=出口面（本出口只留存+SSE 回放，不进模型；进模型面的记忆召回另走
	// pii.SurfaceInput）；blocked 信号的处置理由见 pii_redact.go。
	payload, _ = PiiRedactValue(pii.SurfaceOutput, payload).(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: repo.MustPayload(payload), CreatedAt: time.Now()}
	if err := repo.InsertEvent(ctx, db, &row); err != nil {
		if onDrop != nil {
			onDrop(err)
		}
		return false
	}
	if bus != nil {
		bus.Broadcast(eventbus.Event{
			ID: row.ID, SessionID: sessionID, CaseID: caseID, StepID: stepID,
			Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
		})
	}
	return true
}

// EmitSystemEvent 系统级事件出口（无会话归属）：MCP 池异常、平台级审计事件共用，
// 避免各处手写落库时序。ctx 形参保留调用方签名兼容，语义见 PublishEvent。
func EmitSystemEvent(ctx context.Context, db *gorm.DB, bus *eventbus.Bus, typ, level string, payload map[string]any) {
	PublishEvent(db, bus, "", "", nil, typ, level, payload, nil)
}
