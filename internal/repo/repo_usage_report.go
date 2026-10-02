// 用量/成本报表数据访问（批次八十七）：登录用户 token 预算汇总 + 管理报表取数
// （聚合在 Go 侧做——bq_session 列聚合与 bq_event payload 解析双方言零 SQL 分叉）。
package repo

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// UsageSessionRow 会话用量聚合行（报表用最小列集）。
type UsageSessionRow struct {
	SessionID        string
	Creator          string
	CreatedAt        time.Time
	PromptTokens     int64
	CompletionTokens int64
	LLMCalls         int64
	CostUSD          float64
}

// ListUsageSessionsSince 取时间窗内的会话用量行（含匿名/机器 creator——报表按
// creator 维度聚合时原样透出）。
func ListUsageSessionsSince(ctx context.Context, db *gorm.DB, since time.Time) ([]UsageSessionRow, error) {
	var rows []UsageSessionRow
	err := db.WithContext(ctx).Model(&model.Session{}).
		Select("session_id, creator, created_at, prompt_tokens, completion_tokens, llm_calls, cost_usd").
		Where("created_at >= ?", since).
		Order("created_at ASC").Find(&rows).Error
	return rows, err
}

// ListLLMUsageSince 取时间窗内 llm_usage 事件（payload 原文，Go 侧解析聚合）。
func ListLLMUsageSince(ctx context.Context, db *gorm.DB, since time.Time) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).
		Where("type = ? AND created_at >= ?", "llm_usage", since).
		Order("id ASC").Find(&out).Error
	return out, err
}

// SumSessionTokensByCreatorSince 登录用户 token 预算的当日汇总（prompt+completion）。
func SumSessionTokensByCreatorSince(ctx context.Context, db *gorm.DB, creator string, since time.Time) (int64, error) {
	var total int64
	err := db.WithContext(ctx).Model(&model.Session{}).
		Select("COALESCE(SUM(prompt_tokens + completion_tokens), 0)").
		Where("creator = ? AND created_at >= ?", creator, since).
		Scan(&total).Error
	return total, err
}
