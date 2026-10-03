// 平台总览聚合（控制台仪表盘，对标 OpenOcta overview/usage widgets）：会话分布、
// 7 日用量与趋势、资产健康、待审批、最近审计。全部读既有表与内存视图（无新表）；
// 资产面单面失败降级（该面计 0 + degraded 留痕），仪表盘不因单面故障 500。
package service

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// Overview 总览聚合结果（handler 层直转 IDL 视图）。
type Overview struct {
	Sessions         OverviewSessions
	Usage            OverviewUsage
	Trend            []OverviewTrendPoint
	Assets           OverviewAssets
	ApprovalsPending int64
	RecentAudit      []model.Event
	AgentDist        []repo.AgentCount // 近 7 天专家环节调用 TOP8（柱状图）
	LLM              OverviewLLM
}

// OverviewLLM LLM 链路真实形态（mock 诚实化）：不配 key 的静默 mock 在总览页显形——
// 报告占位结论之外给一个常驻状态面，杜绝「把占位报告当真诊断」的第一体验。
type OverviewLLM struct {
	Mock  bool   `json:"mock"`
	Model string `json:"model"` // 实际缺省链模型名（mock 模式=mock-model）
}

type OverviewSessions struct {
	Total           int64 `json:"total"`
	Active          int64 `json:"active"` // created+running
	WaitingApproval int64 `json:"waiting_approval"`
	Succeeded       int64 `json:"succeeded"`
	Failed          int64 `json:"failed"`
	Cancelled       int64 `json:"cancelled"`
	Today           int64 `json:"today"`
}

type OverviewUsage struct {
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	LLMCalls         int64     `json:"llm_calls"`
	CostUSD          float64   `json:"cost_usd"`
	Sessions7d       int64     `json:"sessions_7d"`
	Since            time.Time `json:"since"`
}

type OverviewTrendPoint struct {
	Date     string  `json:"date"` // 本地时区 MM-DD
	Sessions int64   `json:"sessions"`
	Tokens   int64   `json:"tokens"`
	CostUSD  float64 `json:"cost_usd"`
}

type OverviewAssets struct {
	ExpertsEnabled    int64
	ExpertsTotal      int64
	Skills            int64
	McpEnabled        int64
	McpTotal          int64
	Credentials       int64
	AutomationsActive int64
	Degraded          []string // 聚合失败降级的面（该面计 0）
}

// trendDays 趋势窗口（含今日）。
const trendDays = 7

// trendCap 趋势拉行上限（超大规模降级趋势精度，不阻塞页面）。
const trendCap = 5000

// OverviewSvc 总览聚合服务（纯读；各面服务只取计数，不拖明细大字段）。
type OverviewSvc struct {
	db          *gorm.DB
	experts     *ExpertSvc
	inventory   *InventorySvc
	credentials *CredentialSvc
	automations *AutomationSvc
	llm         OverviewLLM
	llmFn       func() OverviewLLM // 动态查询（SetLLMFunc 注入；nil=构造期快照）
}

// NewOverviewSvc 构造；llm 为装配期已知的 LLM 链路形态（main 由 ModelRouter 传入）。
func NewOverviewSvc(db *gorm.DB, experts *ExpertSvc, inventory *InventorySvc,
	credentials *CredentialSvc, automations *AutomationSvc, llm OverviewLLM) *OverviewSvc {
	return &OverviewSvc{db: db, experts: experts, inventory: inventory,
		credentials: credentials, automations: automations, llm: llm}
}

// SetLLMFunc 注入动态 LLM 形态查询（模型链热换装后总览页跟随；未注入=构造期快照）。
func (s *OverviewSvc) SetLLMFunc(fn func() OverviewLLM) { s.llmFn = fn }

// Aggregate 汇聚各面计数。DB 面（会话/审批）失败按错误上抛（库不可达时全站不可用，
// 降级无意义）；内存/文件面单面失败降级计 0 并记 degraded。
// creator 语义（权限面 2026-09-29）：空 = admin 全量视角；非空 = 普通用户视角——
// 会话统计/用量/趋势/待审批全部按属主过滤，审计与资产健康是平台运营面直接不返回
// （之前全量透出，普通用户可读全系统 token 用量与凭证审计记录，越权在案）。
func (s *OverviewSvc) Aggregate(ctx context.Context, creator string) (*Overview, error) {
	now := time.Now()
	out := &Overview{LLM: s.llm}
	if s.llmFn != nil {
		out.LLM = s.llmFn() // 模型链热换装跟随（settings 页保存后总览页即时反映）
	}

	// ── 会话状态分布 ──
	statusRows, err := repo.CountSessionsByStatus(ctx, s.db, creator)
	if err != nil {
		return nil, err
	}
	for _, r := range statusRows {
		out.Sessions.Total += r.N
		switch r.Status {
		case model.SessionCreated, model.SessionRunning:
			out.Sessions.Active += r.N
		case model.SessionWaitingApproval:
			out.Sessions.WaitingApproval = r.N
		case model.SessionSucceeded:
			out.Sessions.Succeeded = r.N
		case model.SessionFailed:
			out.Sessions.Failed = r.N
		case model.SessionCancelled:
			out.Sessions.Cancelled = r.N
		}
	}

	// ── 7 日用量 + 今日会话 + 趋势分桶（应用层按本地时区切日，§6.0）──
	// Today 从趋势分桶行内推导（实弹审计）：同谓词的第二次全量聚合砍掉。
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	since := dayStart.AddDate(0, 0, -(trendDays - 1))
	agg, err := repo.SumSessionUsage(ctx, s.db, since, creator)
	if err != nil {
		return nil, err
	}
	out.Usage = OverviewUsage{
		PromptTokens: agg.PromptTokens, CompletionTokens: agg.CompletionTokens,
		LLMCalls: agg.LLMCalls, CostUSD: agg.CostUSD, Sessions7d: agg.Sessions, Since: since,
	}

	// Today 从趋势行内推导（实弹审计）：buildTrend 已按同窗口拉行，回传今日会话数，
	// 砍掉同谓词的第二次全量聚合。
	var today int
	out.Trend, today = buildTrend(ctx, s.db, since, now, creator)
	out.Sessions.Today = int64(today)

	// 专家环节调用分布（TOP8；bq_case_step 与会话同库面，失败同上抛）
	out.AgentDist, err = repo.CountStepAgents(ctx, s.db, since, 8, creator)
	if err != nil {
		return nil, err
	}

	// ── 待审批 ──
	pending, err := repo.CountApprovals(ctx, s.db, model.ApprovalPending, creator)
	if err != nil {
		return nil, err
	}
	out.ApprovalsPending = pending

	// ── 最近审计（复用凭证面审计读路径；平台运营面，仅 admin 全量视角返回）──
	if creator == "" {
		if events, err := s.credentials.Audit(ctx, "", 8, 0); err == nil {
			out.RecentAudit = events
		} else {
			s.degrade(&out.Assets, "audit")
		}
	}

	// ── 资产面（单面失败降级；同审计，仅 admin 视角聚合）──
	if creator != "" {
		return out, nil
	}
	if rows, _, _, err := s.experts.List(ctx); err == nil {
		out.Assets.ExpertsTotal = int64(len(rows))
		for _, r := range rows {
			if r.Enabled {
				out.Assets.ExpertsEnabled++
			}
		}
	} else {
		s.degrade(&out.Assets, "experts")
	}
	if rows, err := s.inventory.Skills(ctx); err == nil {
		out.Assets.Skills = int64(len(rows))
	} else {
		s.degrade(&out.Assets, "skills")
	}
	if rows, err := s.inventory.MCPServers(ctx); err == nil {
		out.Assets.McpTotal = int64(len(rows))
		for _, r := range rows {
			if r.Enabled {
				out.Assets.McpEnabled++
			}
		}
	} else {
		s.degrade(&out.Assets, "mcp")
	}
	if rows, err := s.credentials.List(ctx, Viewer{Role: bianqueauth.RoleAdmin}); err == nil { // 平台资产计数与同卡其余项同口径（全量，非 viewer 视角）
		out.Assets.Credentials = int64(len(rows))
	} else {
		s.degrade(&out.Assets, "credentials")
	}
	if rows, err := s.automations.List(ctx, Viewer{Role: bianqueauth.RoleAdmin}); err == nil { // 平台资产计数与同卡其余项同口径（全量 admin 视角；批次一百零六 List 接 Viewer）
		for _, a := range rows {
			if a.Enabled {
				out.Assets.AutomationsActive++
			}
		}
	} else {
		s.degrade(&out.Assets, "automations")
	}
	return out, nil
}

func (s *OverviewSvc) degrade(a *OverviewAssets, face string) {
	a.Degraded = append(a.Degraded, face)
}

// buildTrend 近 7 天逐日趋势：预填全日补零，再按行累加（拉行上限 trendCap）。
// creator 非空时仅统计该属主会话（与 Aggregate 视角一致）。
func buildTrend(ctx context.Context, db *gorm.DB, since, now time.Time, creator string) ([]OverviewTrendPoint, int) {
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	today := 0
	buckets := make(map[string]*OverviewTrendPoint, trendDays)
	out := make([]OverviewTrendPoint, 0, trendDays)
	for i := trendDays - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("01-02")
		out = append(out, OverviewTrendPoint{Date: d})
		buckets[d] = &out[len(out)-1] // 指针必须指向切片元素；指向局部变量则累加丢失
	}
	rows, err := repo.ListSessionsSince(ctx, db, since, trendCap, creator)
	if err != nil {
		return out, 0 // 趋势属展示面：拉行失败返回空桶（日期轴仍在），不拖垮总览
	}
	for _, r := range rows {
		p, ok := buckets[r.CreatedAt.Local().Format("01-02")]
		if !ok {
			continue
		}
		p.Sessions++
		p.Tokens += r.PromptTokens + r.CompletionTokens
		p.CostUSD += r.CostUSD
		// Today 从趋势行内推导（砍掉同谓词的第二次全量聚合，实弹审计）
		if !r.CreatedAt.Local().Before(dayStart) {
			today++
		}
	}
	return out, today
}

// ── 用量/成本报表（批次八十七，spec COMPETENCE_UPLIFT_SPEC §6；admin 视角）──

// UsageDailyRow 按日聚合行。
type UsageDailyRow struct {
	Date             string  `json:"date"`
	Sessions         int     `json:"sessions"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// UsageCreatorRow 按创建者聚合行（排行）。
type UsageCreatorRow struct {
	Creator          string  `json:"creator"`
	Sessions         int     `json:"sessions"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// UsageModelRow 按模型聚合行（llm_usage 事件 payload 解析）。
type UsageModelRow struct {
	Model            string `json:"model"`
	Calls            int    `json:"calls"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
}

// UsageReport 管理报表（daily 全量、creator/model 各 top 10）。
type UsageReport struct {
	Days        int               `json:"days"`
	GeneratedAt string            `json:"generated_at"`
	Daily       []UsageDailyRow   `json:"daily"`
	ByCreator   []UsageCreatorRow `json:"by_creator"`
	ByModel     []UsageModelRow   `json:"by_model"`
}

// UsageReport 聚合时间窗内的会话用量（按日/按 creator，源 bq_session 聚合列）与
// 模型调用（按 model，源 bq_event llm_usage payload）。聚合在 Go 侧做——双方言
// 零 SQL 分叉；窗口内有界（天数钳 1~90）。
func (s *OverviewSvc) UsageReport(ctx context.Context, days int) (*UsageReport, error) {
	if days <= 0 || days > 90 {
		days = 7
	}
	since := time.Now().AddDate(0, 0, -days)
	sessions, err := repo.ListUsageSessionsSince(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	rep := &UsageReport{Days: days, GeneratedAt: time.Now().Format(time.RFC3339),
		Daily: []UsageDailyRow{}, ByCreator: []UsageCreatorRow{}, ByModel: []UsageModelRow{}}

	daily := map[string]*UsageDailyRow{}
	creators := map[string]*UsageCreatorRow{}
	for _, r := range sessions {
		date := r.CreatedAt.Format("2006-01-02")
		d, ok := daily[date]
		if !ok {
			d = &UsageDailyRow{Date: date}
			daily[date] = d
		}
		d.Sessions++
		d.PromptTokens += r.PromptTokens
		d.CompletionTokens += r.CompletionTokens
		d.CostUSD += r.CostUSD

		c, ok := creators[r.Creator]
		if !ok {
			c = &UsageCreatorRow{Creator: r.Creator}
			creators[r.Creator] = c
		}
		c.Sessions++
		c.PromptTokens += r.PromptTokens
		c.CompletionTokens += r.CompletionTokens
		c.CostUSD += r.CostUSD
	}
	for _, d := range daily {
		rep.Daily = append(rep.Daily, *d)
	}
	sort.Slice(rep.Daily, func(i, j int) bool { return rep.Daily[i].Date < rep.Daily[j].Date })
	for _, c := range creators {
		rep.ByCreator = append(rep.ByCreator, *c)
	}
	sort.Slice(rep.ByCreator, func(i, j int) bool {
		ti := rep.ByCreator[i].PromptTokens + rep.ByCreator[i].CompletionTokens
		tj := rep.ByCreator[j].PromptTokens + rep.ByCreator[j].CompletionTokens
		return ti > tj
	})
	if len(rep.ByCreator) > 10 {
		rep.ByCreator = rep.ByCreator[:10]
	}

	// 模型维：llm_usage 事件 payload（Go 侧解析，双方言零分叉）。
	events, err := repo.ListLLMUsageSince(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	models := map[string]*UsageModelRow{}
	for _, ev := range events {
		var p struct {
			Model            string `json:"model"`
			PromptTokens     int64  `json:"prompt_tokens"`
			CompletionTokens int64  `json:"completion_tokens"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil || p.Model == "" {
			continue
		}
		m, ok := models[p.Model]
		if !ok {
			m = &UsageModelRow{Model: p.Model}
			models[p.Model] = m
		}
		m.Calls++
		m.PromptTokens += p.PromptTokens
		m.CompletionTokens += p.CompletionTokens
	}
	for _, m := range models {
		rep.ByModel = append(rep.ByModel, *m)
	}
	sort.Slice(rep.ByModel, func(i, j int) bool {
		return rep.ByModel[i].Calls > rep.ByModel[j].Calls
	})
	if len(rep.ByModel) > 10 {
		rep.ByModel = rep.ByModel[:10]
	}
	return rep, nil
}
