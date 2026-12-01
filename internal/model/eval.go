// 评测域：金标准评测集 / 运行 / 用例结果。
package model

import (
	"time"
)

type EvalSet struct {
	ID        uint64 `json:"id"`
	Name      string `gorm:"size:64;uniqueIndex" json:"name"`
	CasesJSON string `gorm:"type:text" json:"-"`
	CaseCount int    `json:"case_count"`
	// TeamID 团队作用域（批次一百一十六）：空=全局；非空=团队案例集（异队不可见）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedBy string    `gorm:"size:64;column:creator" json:"created_by,omitempty"` // 列名统一批733（迁移0006）
	CreatedAt time.Time `json:"created_at"`
}

func (EvalSet) TableName() string { return "bq_eval_set" }

// EvalRun 评测运行（一批案例顺序回放；真实 LLM 消耗额度——admin 面）。
// 表 bq_eval_run。

type EvalRun struct {
	ID        uint64    `json:"id"`
	SetID     uint64    `gorm:"index" json:"set_id"`
	SetName   string    `gorm:"size:64" json:"set_name"`
	Status    string    `gorm:"size:16;index" json:"status"` // running|succeeded|failed|cancelled
	Total     int       `json:"total"`
	Done      int       `json:"done"`
	RouteHits int       `json:"route_hits"` // 路由维度自动判分命中数（宽口径=期望 slug 命中任一步骤）
	Note      string    `gorm:"size:255" json:"note,omitempty"`
	CreatedBy string    `gorm:"size:64;column:creator" json:"created_by,omitempty"` // 列名统一批733（迁移0006）
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (EvalRun) TableName() string { return "bq_eval_run" }

// EvalCaseResult 单案例结果（路由=期望 slug 命中任一步骤/粘性专家；成本取会话列）。
// 表 bq_eval_case。

type EvalCaseResult struct {
	ID               uint64    `json:"id"`
	RunID            uint64    `gorm:"index:idx_bq_eval_case_run,priority:1" json:"run_id"`
	CaseID           string    `gorm:"size:64;index:idx_bq_eval_case_run,priority:2" json:"case_id"`
	Entry            string    `gorm:"size:16" json:"entry,omitempty"`
	Host             string    `gorm:"size:255" json:"host,omitempty"`
	Input            string    `gorm:"size:255" json:"input,omitempty"` // 截 200 落库（全文在案例集）
	ExpectRoutes     string    `gorm:"type:text" json:"expect_routes,omitempty"`
	SessionID        string    `gorm:"size:64;index" json:"session_id,omitempty"`
	Status           string    `gorm:"size:24" json:"status,omitempty"` // 会话终态
	RouteHit         bool      `json:"route_hit"`
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	LLMCalls         int64     `json:"llm_calls"`
	CostUSD          float64   `json:"cost_usd"`
	Error            string    `gorm:"size:255" json:"error,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (EvalCaseResult) TableName() string { return "bq_eval_case" }

// TicketSource 工单取单源（批次一百零二，G8 双向取单）：定时搜索 Jira 新工单 →
// 建诊断会话 → 结论评论回写工单（闭环）。表 bq_ticket_source。
