// 总览聚合数据访问（控制台仪表盘；纯 SQL 聚合 + 参数化时间比较，双方言同构 §6.0）。
package repo

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// StatusCount 状态计数行（GROUP BY 扫描投影）。
type StatusCount struct {
	Status string `json:"status"`
	N      int64  `json:"n"`
}

// CountSessionsByStatus 会话状态分布（GROUP BY status；未知状态由调用方归类）。
func CountSessionsByStatus(ctx context.Context, db *gorm.DB) ([]StatusCount, error) {
	var out []StatusCount
	err := db.WithContext(ctx).Model(&model.Session{}).
		Select("status", "COUNT(*) as n").
		Group("status").
		Scan(&out).Error
	return out, err
}

// UsageAgg 用量聚合投影；COALESCE 兜空表 SUM=NULL。
type UsageAgg struct {
	Sessions         int64   `json:"sessions"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	LLMCalls         int64   `json:"llm_calls"`
	CostUSD          float64 `json:"cost_usd"`
}

// SumSessionUsage 自 since 起会话用量合计（总览 7 日窗口）。
func SumSessionUsage(ctx context.Context, db *gorm.DB, since time.Time) (UsageAgg, error) {
	var agg UsageAgg
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at >= ?", since).
		Select("COUNT(*) as sessions",
			"COALESCE(SUM(prompt_tokens),0) as prompt_tokens",
			"COALESCE(SUM(completion_tokens),0) as completion_tokens",
			"COALESCE(SUM(llm_calls),0) as llm_calls",
			"COALESCE(SUM(cost_usd),0) as cost_usd").
		Scan(&agg).Error
	return agg, err
}

// SessionUsageRow 趋势分桶用的会话用量行（created_at 经 GORM 字段转换，双方言 time.Time 直扫）。
type SessionUsageRow struct {
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	CostUSD          float64   `json:"cost_usd"`
	CreatedAt        time.Time `json:"created_at"`
}

// AgentCount 专家环节执行分布行（总览「专家调用分布」柱状图数据源）。
type AgentCount struct {
	Agent string `json:"agent"`
	N     int64  `json:"n"`
}

// CountStepAgents 自 since 起按 agent_slug 分组统计环节执行次数（降序取前 limit）。
// 别名排序（ORDER BY n）双方言均支持输出列引用。
func CountStepAgents(ctx context.Context, db *gorm.DB, since time.Time, limit int) ([]AgentCount, error) {
	var out []AgentCount
	err := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("created_at >= ?", since).
		Select("agent_slug as agent", "COUNT(*) as n").
		Group("agent_slug").Order("n DESC").Limit(limit).
		Scan(&out).Error
	return out, err
}

// ListSessionsSince 自 since 起会话用量行（老→新），供应用层按日分桶——
// 时间分桶函数（strftime/date_trunc）双方言不同构，§6.0 约定在应用层做；
// 上限 cap 截断（超大规模降级趋势精度，不阻塞页面）。
func ListSessionsSince(ctx context.Context, db *gorm.DB, since time.Time, cap int) ([]SessionUsageRow, error) {
	var out []SessionUsageRow
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at >= ?", since).
		Select("prompt_tokens", "completion_tokens", "cost_usd", "created_at").
		Order("id ASC").Limit(cap).
		Find(&out).Error
	return out, err
}
