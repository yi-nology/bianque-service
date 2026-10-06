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
// creator 非空时仅统计该属主会话（总览普通用户态），空 = 全量（admin）。
func CountSessionsByStatus(ctx context.Context, db *gorm.DB, creator string) ([]StatusCount, error) {
	var out []StatusCount
	q := db.WithContext(ctx).Model(&model.Session{})
	if creator != "" {
		q = q.Where("creator = ?", creator)
	}
	err := q.Select("status", "COUNT(*) as n").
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

// SumSessionUsage 自 since 起会话用量合计（总览窗口）。creator 非空时仅该属主。
func SumSessionUsage(ctx context.Context, db *gorm.DB, since time.Time, creator string) (UsageAgg, error) {
	var agg UsageAgg
	q := db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at >= ?", since)
	if creator != "" {
		q = q.Where("creator = ?", creator)
	}
	err := q.Select("COUNT(*) as sessions",
		"COALESCE(SUM(prompt_tokens),0) as prompt_tokens",
		"COALESCE(SUM(completion_tokens),0) as completion_tokens",
		"COALESCE(SUM(llm_calls),0) as llm_calls",
		"COALESCE(SUM(cost_usd),0) as cost_usd").
		Scan(&agg).Error
	return agg, err
}

// SumSessionUsageBetween [since, until) 半开窗口用量合计（总览同环比：当前窗与
// 上一窗同构各查一次，批次一百五十八）。
func SumSessionUsageBetween(ctx context.Context, db *gorm.DB, since, until time.Time, creator string) (UsageAgg, error) {
	var agg UsageAgg
	q := db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at >= ? AND created_at < ?", since, until)
	if creator != "" {
		q = q.Where("creator = ?", creator)
	}
	err := q.Select("COUNT(*) as sessions",
		"COALESCE(SUM(prompt_tokens),0) as prompt_tokens",
		"COALESCE(SUM(completion_tokens),0) as completion_tokens",
		"COALESCE(SUM(llm_calls),0) as llm_calls",
		"COALESCE(SUM(cost_usd),0) as cost_usd").
		Scan(&agg).Error
	return agg, err
}

// CountSessionsByStatusBetween [since, until) 窗口状态分布（窗口成功率同环比，
// 批次一百五十八；全量版见 CountSessionsByStatus）。
func CountSessionsByStatusBetween(ctx context.Context, db *gorm.DB, since, until time.Time, creator string) ([]StatusCount, error) {
	var out []StatusCount
	q := db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at >= ? AND created_at < ?", since, until)
	if creator != "" {
		q = q.Where("creator = ?", creator)
	}
	err := q.Select("status", "COUNT(*) as n").
		Group("status").
		Scan(&out).Error
	return out, err
}

// SessionUsageRow 趋势分桶用的会话用量行（created_at 经 GORM 字段转换，双方言 time.Time 直扫）。
type SessionUsageRow struct {
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	CostUSD          float64   `json:"cost_usd"`
	CreatedAt        time.Time `json:"created_at"`
	Status           string    `json:"status"`     // 逐日失败曲线/诊断时长（终态）判据（批次一百五十八）
	UpdatedAt        time.Time `json:"updated_at"` // 终态会话时长终点（诊断时长 = UpdatedAt-CreatedAt）
}

// AgentCount 专家环节执行分布行（总览「专家调用分布」柱状图数据源）。
type AgentCount struct {
	Agent string `json:"agent"`
	N     int64  `json:"n"`
}

// CountStepAgents 自 since 起按 agent_slug 分组统计环节执行次数（降序取前 limit）。
// 别名排序（ORDER BY n）双方言均支持输出列引用。creator 非空时经会话属主子查询过滤
// （bq_case_step 无属主列，归属以 bq_session.creator 为准）。
func CountStepAgents(ctx context.Context, db *gorm.DB, since time.Time, limit int, creator string) ([]AgentCount, error) {
	var out []AgentCount
	q := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("created_at >= ?", since)
	if creator != "" {
		q = q.Where("session_id IN (SELECT session_id FROM bq_session WHERE creator = ?)", creator)
	}
	err := q.Select("agent_slug as agent", "COUNT(*) as n").
		Group("agent_slug").Order("n DESC").Limit(limit).
		Scan(&out).Error
	return out, err
}

// ListSessionsSince 自 since 起会话用量行（老→新），供应用层按日分桶——
// 时间分桶函数（strftime/date_trunc）双方言不同构，§6.0 约定在应用层做；
// 上限 cap 截断（超大规模降级趋势精度，不阻塞页面）。creator 非空时仅该属主。
func ListSessionsSince(ctx context.Context, db *gorm.DB, since time.Time, cap int, creator string) ([]SessionUsageRow, error) {
	var out []SessionUsageRow
	q := db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at >= ?", since)
	if creator != "" {
		q = q.Where("creator = ?", creator)
	}
	err := q.Select("prompt_tokens", "completion_tokens", "cost_usd", "created_at", "status", "updated_at").
		Order("id ASC").Limit(cap).
		Find(&out).Error
	return out, err
}

// CountSessionsFollowupBetween 跟进率窗口计数（批次一百八十九 R5 第一步）：窗口内成功
// 会话中终报 JSON 携带 needs_followup 键的占比。键存在即非空（协议 omitempty 序列化），
// LIKE 判键跨 sqlite/postgres 一致；creator 语义与 CountSessionsByStatusBetween 同口径。
func CountSessionsFollowupBetween(ctx context.Context, db *gorm.DB, since, until time.Time, creator string) (total, withFollowup int64, err error) {
	base := func() *gorm.DB {
		q := db.WithContext(ctx).Model(&model.Session{}).
			Where("created_at >= ? AND created_at < ? AND status = ?", since, until, "succeeded")
		if creator != "" {
			q = q.Where("creator = ?", creator)
		}
		return q
	}
	if err = base().Count(&total).Error; err != nil {
		return 0, 0, err
	}
	if err = base().Where("final_report_json LIKE ?", `%"needs_followup"%`).Count(&withFollowup).Error; err != nil {
		return 0, 0, err
	}
	return total, withFollowup, nil
}
