// 总览洞察面数据访问（批次一百五十八，对标 Langfuse quality/latency、Keep 告警面、
// AgentOps live feed）：失败归因/合议质量/时延样本/告警汇总/实时活动流。
// 全部现表聚合零新表；payload 一律 Go 侧解析（双方言零 SQL 分叉 §6.0）。
package repo

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// ListEventsByTypeSince 自 since 起指定类型事件（ASC，cap 截断）——verdict_judged
// 合议质量与 session_finished 失败归因共用（两者皆低频）。creator 非空经会话属主子查询。
func ListEventsByTypeSince(ctx context.Context, db *gorm.DB, evType string, since time.Time, cap int, creator string) ([]model.Event, error) {
	var out []model.Event
	q := db.WithContext(ctx).Model(&model.Event{}).
		Where("type = ? AND created_at >= ?", evType, since)
	if creator != "" {
		q = q.Where("session_id IN (SELECT session_id FROM bq_session WHERE creator = ?)", creator)
	}
	err := q.Order("id ASC").Limit(cap).Find(&out).Error
	return out, err
}

// ListLLMUsageSamplesSince llm_usage 时延样本（近偏置：ORDER id DESC 取最近 cap 条——
// 大窗口下全量拉行成本高，p50/p95 用最近样本窗足够代表；调用方还原 ASC 无影响）。
func ListLLMUsageSamplesSince(ctx context.Context, db *gorm.DB, since time.Time, cap int, creator string) ([]model.Event, error) {
	var out []model.Event
	q := db.WithContext(ctx).Model(&model.Event{}).
		Where("type = ? AND created_at >= ?", "llm_usage", since)
	if creator != "" {
		q = q.Where("session_id IN (SELECT session_id FROM bq_session WHERE creator = ?)", creator)
	}
	err := q.Order("id DESC").Limit(cap).Find(&out).Error
	return out, err
}

// AlertSeverityCount 告警严重度计数行（GROUP BY 扫描投影）。
type AlertSeverityCount struct {
	Severity string `json:"severity"`
	N        int64  `json:"n"`
}

// CountAlertsBySeveritySince 窗口内告警按严重度计数（告警汇总卡；平台面，admin 视角）。
func CountAlertsBySeveritySince(ctx context.Context, db *gorm.DB, since time.Time) ([]AlertSeverityCount, error) {
	var out []AlertSeverityCount
	err := db.WithContext(ctx).Model(&model.Alert{}).
		Where("created_at >= ?", since).
		Select("severity", "COUNT(*) as n").
		Group("severity").
		Scan(&out).Error
	return out, err
}

// ListRecentAlerts 窗口内最近告警（最小列集；行点击直达关联会话）。
func ListRecentAlerts(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]model.Alert, error) {
	var out []model.Alert
	err := db.WithContext(ctx).Model(&model.Alert{}).
		Select("source, severity, host, title, status, session_id, starts_at, created_at").
		Where("created_at >= ?", since).
		Order("id DESC").Limit(limit).
		Find(&out).Error
	return out, err
}

// ActivityRow 实时活动流行（总览活动流 SSE 帧源；join 会话取标题与属主过滤）。
type ActivityRow struct {
	ID        uint64    `json:"id"`
	SessionID string    `json:"session_id"`
	Type      string    `json:"type"`
	Level     string    `json:"level"`
	Title     string    `json:"title"`
	Creator   string    `json:"creator"`
	CreatedAt time.Time `json:"created_at"`
}

// ActivityTypes 活动流收录的事件类型（高信号族：生命周期/告警/审批/合议/违规/降级/
// 追问/队列弃单/MCP 池）。高频流式族（text_delta/reasoning_delta/llm_usage/tool_call/
// tool_result/todo_updated/context_composition 等）不进活动流——那是会话详情页思维流的本体。
var ActivityTypes = []string{
	"session_created", "session_finished", "alert_received",
	"approval_requested", "approval_decided", "approval_expired",
	"verdict_judged", "report_violation", "remediation_executed", "execution_degraded",
	"clarify_asked", "queue_abandoned", "mcp_pool_error",
}

// ListActivityAfter 游标尾随（id > after，ASC 补帧）。join bq_session 供标题展示与
// 属主过滤——非 admin 仅收自己会话的事件，admin 全量。
func ListActivityAfter(ctx context.Context, db *gorm.DB, after uint64, limit int, creator string) ([]ActivityRow, error) {
	var out []ActivityRow
	q := db.WithContext(ctx).Table("bq_event").
		Joins("JOIN bq_session ON bq_session.session_id = bq_event.session_id").
		Where("bq_event.id > ? AND bq_event.type IN ?", after, ActivityTypes).
		Select("bq_event.id AS id, bq_event.session_id AS session_id, bq_event.type AS type, " +
			"bq_event.level AS level, bq_event.created_at AS created_at, " +
			"bq_session.title AS title, bq_session.creator AS creator")
	if creator != "" {
		q = q.Where("bq_session.creator = ?", creator)
	}
	err := q.Order("bq_event.id ASC").Limit(limit).
		Scan(&out).Error
	return out, err
}

// ListActivityRecent 连接期回放：最近 limit 条活动（DESC 取最近 N 条再原地倒序成
// ASC 返回，调用方按序幂等喂帧）。
func ListActivityRecent(ctx context.Context, db *gorm.DB, limit int, creator string) ([]ActivityRow, error) {
	var out []ActivityRow
	q := db.WithContext(ctx).Table("bq_event").
		Joins("JOIN bq_session ON bq_session.session_id = bq_event.session_id").
		Where("bq_event.type IN ?", ActivityTypes).
		Select("bq_event.id AS id, bq_event.session_id AS session_id, bq_event.type AS type, " +
			"bq_event.level AS level, bq_event.created_at AS created_at, " +
			"bq_session.title AS title, bq_session.creator AS creator")
	if creator != "" {
		q = q.Where("bq_session.creator = ?", creator)
	}
	if err := q.Order("bq_event.id DESC").Limit(limit).Scan(&out).Error; err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}
