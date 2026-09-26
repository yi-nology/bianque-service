// Event 聚合数据访问（append-only：只 INSERT，不提供任何 UPDATE 路径；MarkEventNotified
// 的推送标记列除外，见 repo_notify.go）。含恢复扫描用的事件静默时间口径（双方言同构）。
package repo

import (
	"context"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// InsertEvent 落一条审计事件。
func InsertEvent(ctx context.Context, db *gorm.DB, e *model.Event) error {
	return db.WithContext(ctx).Create(e).Error
}

// ListEvents 会话事件（SSE 断线续看按 afterID）。
func ListEvents(ctx context.Context, db *gorm.DB, sessionID string, afterID uint64, limit int) ([]model.Event, error) {
	var out []model.Event
	q := db.WithContext(ctx).Where("session_id = ?", sessionID)
	if afterID > 0 {
		q = q.Where("id > ?", afterID)
	}
	err := q.Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListEventsByType 最近 limit 条指定类型事件（id 升序返回；多轮对话历史构建用，
// DESC 取尾再反转——ASC+Limit 只会拿到最早的 N 条）。
func ListEventsByType(ctx context.Context, db *gorm.DB, sessionID, typ string, limit int) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).Where("session_id = ? AND type = ?", sessionID, typ).
		Order("id DESC").Limit(limit).Find(&out).Error
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// ListAuditEvents 系统级审计分页查询（type 前缀过滤；id 倒序=时间倒序，limit≤200 缺省 50）。
// 凭证平面审计轨迹页与后续系统审计端点共用（spec 2026-09-11 §10）。
// auditSessionFlowTypes 会话流水事件（实弹审计）：无 type_prefix 时会混入审计口径刷屏
// （payload 原文直出超出 audit.go「系统级审计」契约）——按类型黑名单排除，保留
// automation_*/credential_*/approval_*/expert_* 等系统级事件。
var auditSessionFlowTypes = []string{
	"user_input", "reasoning", "text", "tool_call", "tool_result",
	"step_started", "step_finished", "session_created", "session_finished",
	"llm_usage", "report_validated", "report_violation", "intent_routed",
	"session_status", "execution_result", "approval_decided",
	"report_delta", // 报告增量流（SSE 真打字机）单会话数十条，不入会刷屏系统审计列表
}

func ListAuditEvents(ctx context.Context, db *gorm.DB, typePrefix string, limit, offset int) ([]model.Event, error) {
	limit = ClampLimitFallback(limit)
	offset = ClampOffset(offset)
	q := db.WithContext(ctx).Model(&model.Event{})
	if typePrefix != "" {
		q = q.Where(`type LIKE ? ESCAPE '\'`, escapeLike(typePrefix)+"%")
	} else {
		q = q.Where("type NOT IN ?", auditSessionFlowTypes)
	}
	var out []model.Event
	err := q.Order("id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

// LastEventAt 会话最近一条事件时间（无事件返回零值）。恢复扫描以事件静默判"编排已死"：
// 活跃编排即便长步骤期间无状态写入，reasoning/tool_call/执行进度事件也在持续产生。
// SQLite 聚合函数绕过驱动的时间转换，MAX(created_at) 以字符串返回——直接 Scan *time.Time
// 会 unsupported Scan（实弹 2026-09-10：恢复循环因此永远 continue 跳过，搁浅会话永不
// 回收）。Raw+Row 按 driver.Value 原样承接（PG=time.Time，SQLite glebarez=string），
// 双方言同构。
func LastEventAt(ctx context.Context, db *gorm.DB, sessionID string) (time.Time, error) {
	var last any
	err := db.WithContext(ctx).Raw(
		"SELECT MAX(created_at) FROM "+model.Event{}.TableName()+" WHERE session_id = ?",
		sessionID,
	).Row().Scan(&last)
	if err != nil || last == nil {
		return time.Time{}, err
	}
	switch v := last.(type) {
	case time.Time:
		return v, nil
	case string:
		return parseEventTime(v)
	case []byte:
		return parseEventTime(string(v))
	default:
		return time.Time{}, fmt.Errorf("LastEventAt: 未知的 MAX(created_at) 类型 %T", last)
	}
}

func parseEventTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999-07:00", // GORM/glebarez 写入形如 2026-09-10 01:12:09.79612+08:00
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		time.RFC3339Nano,
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("LastEventAt: 无法解析事件时间 %q", s)
}
