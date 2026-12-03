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
	TeamID           string // 挂团会话的团队 slug（空=个人会话；团队段聚合用，批次一百五十八）
	Status           string // 终态判据（诊断时长只计 succeeded/failed/cancelled）
	CreatedAt        time.Time
	UpdatedAt        time.Time
	PromptTokens     int64
	CompletionTokens int64
	LLMCalls         int64
	CostUSD          float64
	// 档位分布（M5-B 收口 issue #5「档位使用分布」评估项）：三套正交档位原值，
	// 空串=缺省档（不臆造映射；展示层标 default）。
	ConvMode   string
	PolicyMode string
	Thinking   string
}

// ListUsageSessionsSince 取时间窗内的会话用量行（含匿名/机器 creator——报表按
// creator 维度聚合时原样透出）。
func ListUsageSessionsSince(ctx context.Context, db *gorm.DB, since time.Time) ([]UsageSessionRow, error) {
	var rows []UsageSessionRow
	err := db.WithContext(ctx).Model(&model.Session{}).
		Select("session_id, creator, team_id, status, created_at, updated_at, prompt_tokens, completion_tokens, llm_calls, cost_usd, conv_mode, policy_mode, thinking").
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
