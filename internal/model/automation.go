// 自动化域：定时任务与其运行记录。
package model

import (
	"time"
)

type Automation struct {
	ID          string     `gorm:"size:32;primaryKey" json:"id"`
	Title       string     `gorm:"size:128" json:"title"` // 人读名（保留用户排期原话）
	Enabled     bool       `json:"enabled"`
	TriggerType string     `gorm:"size:8" json:"trigger_type"` // cron | run_at
	CronExpr    string     `gorm:"size:64" json:"cron_expr"`   // trigger_type=cron：ekit cron.Parse（5 字段或 @every/@daily 简语）
	RunAt       *time.Time `json:"run_at"`                     // trigger_type=run_at：一次性触发时刻
	Entry       string     `gorm:"size:16" json:"entry"`       // incident|patrol|query（同会话白名单）
	Input       string     `gorm:"type:text" json:"input"`     // 到点会话输入（≤8000，同 maxInputLen）
	Host        string     `json:"host"`                       // 空=localhost（同 Create 规则）
	// Cluster K8s 集群目标（=kubeconfig 凭证名）：到点会话以集群面诊断（k8sgpt）；非空时
	// host 置空（二态互斥）。Create/Update 校验须为启用中的凭证（到点才炸→创建时就明说）。
	Cluster       string `gorm:"size:64" json:"cluster"`
	ExpertSlug    string `gorm:"size:64" json:"expert_slug"`   // 绑定执行专家；空=按 entry 自动路由（存量不变）
	OverlapPolicy string `gorm:"size:8" json:"overlap_policy"` // skip（默认）| parallel
	MaxRuns       int    `json:"max_runs"`                     // 0=无限
	RunCount      int    `json:"run_count"`                    // 已实跑次数（不含 skipped；排期口径——TriggerNow 走 TouchAutomationLastRun 不 bump）
	Status        string `gorm:"size:16;index" json:"status"`  // active|paused|completed|failed（词表见 AutomationStatus*；批608 起 paused/failed 词表面先行——Svc.SetEnabled 映射 pause/resume/restart，运行期不自动置 failed）
	// ScheduleRule 权威调度事实（批608，对标 ZCode scheduleRule）：JSON 文本列（ScheduleRule
	// 结构在 service/automation——model 零内部导入红线，这里只存串）；**空=存量 cron-only
	// 规则，调度回退解析 CronExpr，行为与批608 前逐字一致**。CronExpr 在 schedule_rule 非空
	// 时退化为「兼容展示」（调度不认它），展示优先 schedule_rule。
	ScheduleRule string `gorm:"type:text" json:"schedule_rule,omitempty"`
	// ClearScheduleRule 仅 Update 部分提交语义:true=显式改回 cron-only 权威(清空 schedule_rule);
	// false/未设=携带才覆盖,未携带不动。Create 路径不用(全量语义)。
	ClearScheduleRule bool `gorm:"-" json:"-"`
	// LastError 失败终态留痕（last_error；人工可读后决定 restart 或删除）。
	LastError string `gorm:"size:512" json:"last_error,omitempty"`
	// 健康与失败处理（批681）：FailureThreshold=连续失败阈值（0=缺省 3，有效 1..20）；
	// AutoPauseOnFailure=跨阈自动置 failed（缺省关——缺省只告警，不静默停巡检）。
	FailureThreshold   int  `json:"failure_threshold"`
	AutoPauseOnFailure bool `json:"auto_pause_on_failure"`
	// AutoPauseSet 仅 Update 部分提交语义：true=请求携带了开关值（区分「不改」与显式 false）。
	AutoPauseSet bool `gorm:"-" json:"-"`
	// ConsecutiveFailures / HealthNotifiedStreak：健康扫描维护（批681）。前者=当前连败数
	// （列表直读）；后者=通知节流游标（T/2T/3T… 档位），内部字段不上 view（json:"-"）。
	ConsecutiveFailures  int        `json:"consecutive_failures"`
	HealthNotifiedStreak int        `json:"-"`
	NextRunAt            *time.Time `json:"next_run_at"` // 冗余下次触发锚点（列表展示 + 扫描兜底判据）
	LastRunAt            *time.Time `json:"last_run_at"`
	LastSessionID        string     `gorm:"size:64" json:"last_session_id"`
	PolicyMode           string     `gorm:"size:16" json:"policy_mode"` // 到点会话的执行策略模式（同 Session.PolicyMode）；空=confirm
	// TeamID 团队作用域（批次一百零六，入口平面团队化延伸）：语义同 ImChannel/TicketSource
	//——空=全局仅 admin 管理；非空=成员可管理本队规则（巡检 cron 属此平面），到点产出
	// 会话随入口落团（成员只读可见）。只在创建/覆盖时设置（同 host 只覆盖不清空 MVP）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedBy string    `gorm:"size:64;column:creator" json:"created_by"` // JWT sub；列名统一批733（迁移0006）
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Automation) TableName() string { return "bq_automation" }

// AutomationRun 自动化运行历史：(AutomationID, FireTS) 唯一约束是运行幂等键——
// 定时任务/扫描兜底/多副本并发触发同一拍时，唯一约束裁定唯一 winner（spec §4.4）。
// 表 bq_automation_run。

type AutomationRun struct {
	ID           uint64 `gorm:"primaryKey" json:"id"`
	AutomationID string `gorm:"size:32;uniqueIndex:uq_auto_fire" json:"automation_id"`
	FireTS       int64  `gorm:"uniqueIndex:uq_auto_fire" json:"fire_ts"` // 预约触发锚点（Unix 秒，非实际时刻）
	Status       string `gorm:"size:24;index" json:"status"`             // created | skipped_overlap | failed_enqueue（词表见 AutomationRun*）
	Outcome      string `gorm:"size:16;index" json:"outcome"`            // 会话终态回写（批608，FR-12 顺势接线）：空=未回写;succeeded|failed|needs_review；只写一次不覆盖
	SessionID    string `gorm:"size:64;index" json:"session_id"`
	// TraceID 本拍排障链路 ID（M6，spec §5A.8/§6.4：32 位 hex，与产线日志同构）：
	// 触发即生成（先于建会话，留待失败拍也能对账），成功建会话后回写同值到
	// bq_session.trace_id ——「run 记录 → 会话 → 日志」一条链可复制排障。
	TraceID   string    `gorm:"size:32;index" json:"trace_id,omitempty"`
	Error     string    `gorm:"size:512" json:"error,omitempty"` // failed_enqueue 时的最后一次失败原因
	CreatedAt time.Time `json:"created_at"`
}

func (AutomationRun) TableName() string { return "bq_automation_run" }

// AutomationRunHistoryKeep 每规则运行历史保留条数（M6，spec §6.4 LoopForge 200 条口径）：
// 每次实跑/跳过后按 fire_ts 倒序剪枝，超出即删旧行。删除规则时历史仍保留（追溯），
// 但不再增长；剪枝是「活跃规则」的滚动窗口，不是全局清理。
const AutomationRunHistoryKeep = 200

// Alert 外部告警接入记录（A2 告警驱动面，spec 2026-09-14-aiops-uplift-design §2）：
// fingerprint+starts_at 联合幂等锚点（照 AutomationRun 唯一约束防双跑先例）——先落
// received 行占坑再建会话，唯一索引裁定并发唯一 winner（防重投双开会话）；
// status: received →（creating 认领过渡）→ session_created / merged → resolved。
// 表 bq_alert。
