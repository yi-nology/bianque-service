package extapi

// wire.go — 外部接入面的线上格式（JSON）。**单一事实源**：挂件（widget.js）与
// Go SDK（sdk/bianque）都按这份契约消费；字段增删=契约变更 ⇒ Version 递增。
//
// 命名纪律（沿用本仓「返回结构统一」口径）：
//   - `count`/`total`/`truncated` 三件套只在列表面出现；
//   - 运行面用 `run_id`（=扁鹊会话 ID），别再叫 session_id 制造两套心智；
//   - 报告被裁剪时必须同时给 `report_truncated=true`（不许静默截断）。

// Workflow 工作流（链模板）视图。
type Workflow struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	// Source  来源：custom=平台自建链模板；pack=包声明链（随包发布，只读）。
	Source string `json:"source"`
}

// WorkflowList 工作流清单响应。
type WorkflowList struct {
	Workflows []Workflow `json:"workflows"`
	// Vars 工作流变量词表（平台级单源，与控制台同一份 agents.GraphVarKeysView）。
	Vars VarView `json:"vars,omitempty"`
}

// VarView 变量词表（节点产出键 + 系统变量）。
type VarView struct {
	NodeKeys map[string][]string `json:"node_keys,omitempty"`
	SysVars  []string            `json:"sys_vars,omitempty"`
}

// RunRequest 启动一次工作流运行的请求体。
type RunRequest struct {
	// Workflow 工作流标识（slug）。**路径形态入口**下由路径段给出；请求体形态
	// （POST /v1/runs）下由此字段给出——slug 含斜杠，走路径必须 %2F 编码，故主推请求体。
	Workflow string `json:"workflow,omitempty"`
	// Input 本轮诉求（必填）——工作流的输入面。
	Input string `json:"input"`
	// Host 目标主机（与 Cluster 互斥；都空=平台缺省本机）。
	Host string `json:"host,omitempty"`
	// Cluster K8s 集群凭证名（与 Host 互斥）。
	Cluster string `json:"cluster,omitempty"`
	// Wait true=同步等到终态再返回（长耗时；挂件默认 false+事件流）。
	Wait bool `json:"wait,omitempty"`
	// TimeoutSeconds 同步等待上限（秒）；0=缺省 900。
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// RunView 运行视图（一次工作流运行的当前态）。
type RunView struct {
	RunID       string `json:"run_id"`
	CaseID      string `json:"case_id,omitempty"`
	Workflow    string `json:"workflow,omitempty"`
	Status      string `json:"status"`
	CurrentStep string `json:"current_step,omitempty"`
	Title       string `json:"title,omitempty"`
	Host        string `json:"host,omitempty"`
	Cluster     string `json:"cluster,omitempty"`
	// Steps 环节清单（谁在跑、跑没跑成）。
	Steps []StepView `json:"steps,omitempty"`
	// Report 定稿报告（Markdown 文本）。报告未定时为空串。
	Report string `json:"report,omitempty"`
	// ReportTruncated 报告被裁剪（配合 Report 使用：裁掉的是尾部）。
	ReportTruncated bool `json:"report_truncated,omitempty"`
	// ElapsedMS 端到端耗时（毫秒）。
	ElapsedMS int64 `json:"elapsed_ms,omitempty"`
	// 用量与成本（平台侧计价；未配价=0）。
	PromptTokens     int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens int64   `json:"completion_tokens,omitempty"`
	LLMCalls         int64   `json:"llm_calls,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
	CreatedAt        string  `json:"created_at,omitempty"`
	UpdatedAt        string  `json:"updated_at,omitempty"`
}

// StepView 环节视图。
type StepView struct {
	Seq        int    `json:"seq,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Type       string `json:"type,omitempty"`
	Status     string `json:"status,omitempty"`
	Error      string `json:"error,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
}

// QuestionRequest 二次提问请求体（**同会话续跑**，不是新建会话）。
type QuestionRequest struct {
	// Question 追问内容（必填）。
	Question string `json:"question"`
	// Wait true=同步等本轮答复再返回。
	Wait bool `json:"wait,omitempty"`
	// TimeoutSeconds 同步等待上限（秒）；0=缺省 900。
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// AnswerView 二次提问的答复视图。
type AnswerView struct {
	RunID    string `json:"run_id"`
	Question string `json:"question"`
	// Answer 本轮答复文本（流式文本；平台未产出文字时为空串——空≠失败，
	// 失败看 Status）。
	Answer string `json:"answer"`
	// Status 本轮终态（succeeded/failed/cancelled/timed_out；未终态=进行中）。
	Status string `json:"status"`
	// Report 本轮定稿报告（**仅本轮新产出的**；与提问前相同的旧报告不算本轮产出）。
	Report string `json:"report,omitempty"`
	// ElapsedMS 本轮耗时（毫秒）。
	ElapsedMS int64 `json:"elapsed_ms,omitempty"`
	// TimedOut true=等待超时（轮次仍在跑，调用方可用 run_id 继续看）。
	TimedOut bool `json:"timed_out,omitempty"`
	// Note 附注（如「卡在审批闸，追问已排队」）：**给调用方看的人话**，
	// 解释「为什么这轮没有新答复」。空=无附注。
	Note string `json:"note,omitempty"`
}

// EventFrame 事件流帧（SSE data 载荷）。
type EventFrame struct {
	// Type 事件类型（turn_started/text_delta/report_delta/step_finished/turn_ended…）。
	Type string `json:"type"`
	// Text 文本增量（text_delta/report_delta；`?body=report` 时只发 report_delta）。
	Text string `json:"text,omitempty"`
	// Status 终态名（turn_ended）。
	Status string `json:"status,omitempty"`
	// Agent 环节专家（step_finished）。
	Agent string `json:"agent,omitempty"`
	// StepStatus 环节状态（step_finished）。
	StepStatus string `json:"step_status,omitempty"`
}
