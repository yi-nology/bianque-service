// 平台总览聚合（控制台仪表盘，对标 OpenOcta overview/usage widgets）：会话分布、
// 7 日用量与趋势、资产健康、待审批、最近审计。全部读既有表与内存视图（无新表）；
// 资产面单面失败降级（该面计 0 + degraded 留痕），仪表盘不因单面故障 500。
package overview

import (
	"context"
	"encoding/json"
	"github.com/oekit/gormx/tenant"
	"sort"
	"time"

	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/automation"
	"git.enjoye.top/enjoydream/bianque/internal/service/credential"
	"git.enjoye.top/enjoydream/bianque/internal/service/expert"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/inventory"
	"github.com/oekit/pkg/timex"
)

// Overview 总览聚合结果（handler 层直转视图；洞察面字段见 overview_insight.go）。
type Overview struct {
	Sessions         OverviewSessions
	Usage            OverviewUsage
	Trend            []OverviewTrendPoint
	Assets           OverviewAssets
	ApprovalsPending int64
	RecentAudit      []model.Event
	AgentDist        []repo.AgentCount // 近窗口专家环节调用 TOP8（柱状图）
	LLM              OverviewLLM
	WindowDays       int                 // 聚合窗口天数（7/14/30，批次一百五十八）
	Latency          *OverviewLatency    // LLM 调用时延分位（nil=取数失败卡隐藏）
	Quality          *OverviewQuality    // 合议质量
	Followups        *OverviewFollowup   // 跟进率（批次一百八十九 R5 第一步；nil=取数失败卡隐藏）
	Route            *OverviewRouteStats // 路由轨道观察（批次二百四十一 R3 看板数据源；nil=取数失败卡隐藏）
	Failures         *OverviewFailures   // 失败归因
	Alerts           *OverviewAlerts     // 告警汇总（仅 admin 视角聚合）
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
	// 窗口可靠性（批次一百五十八）：completed=succeeded+failed（取消/在途不计分母），
	// SuccessRate 为窗口内成功率 0-100，Prev 为紧邻上一同长窗口（同环比）。
	Completed       int64   `json:"completed"`
	SuccessRate     float64 `json:"success_rate"`
	SuccessRatePrev float64 `json:"success_rate_prev"`
}

type OverviewUsage struct {
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	LLMCalls         int64     `json:"llm_calls"`
	CostUSD          float64   `json:"cost_usd"`
	Sessions7d       int64     `json:"sessions_7d"` // 窗口内会话数（历史字段名保留）
	Since            time.Time `json:"since"`
	// 同环比（紧邻上一同长窗口，批次一百五十八）。
	SessionsPrev int64   `json:"sessions_prev"`
	TokensPrev   int64   `json:"tokens_prev"` // prompt+completion 合计
	LLMCallsPrev int64   `json:"llm_calls_prev"`
	CostUSDPrev  float64 `json:"cost_usd_prev"`
	// DurationMin 窗口内终态会话时长合计（分钟，UpdatedAt-CreatedAt）——诊断负荷
	// 人读口径（对齐 n8n Insights「投入产出」叙事，非虚构「节省工时」）。
	DurationMin int64 `json:"duration_min"`
}

type OverviewTrendPoint struct {
	Date     string  `json:"date"` // 本地时区 MM-DD
	Sessions int64   `json:"sessions"`
	Failed   int64   `json:"failed"` // 逐日失败数（失败曲线）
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

// overviewWindows 总览时间窗档位（前端窗口切换器同源；非法值回落 7）。
var overviewWindows = map[int]bool{7: true, 14: true, 30: true}

func clampWindowDays(days int) int {
	if overviewWindows[days] {
		return days
	}
	return 7
}

// trendCap 趋势拉行上限（超大规模降级趋势精度，不阻塞页面）。
const trendCap = 5000

// OverviewSvc 总览聚合服务（纯读；各面服务只取计数，不拖明细大字段）。
type OverviewSvc struct {
	db          *gorm.DB
	store       *repo.Store
	experts     *expert.ExpertSvc
	inventory   *inventory.InventorySvc
	credentials *credential.CredentialSvc
	automations *automation.AutomationSvc
	llm         OverviewLLM
	llmFn       func() OverviewLLM // 动态查询（SetLLMFunc 注入；nil=构造期快照）
}

// NewOverviewSvc 构造；llm 为装配期已知的 LLM 链路形态（main 由 ModelRouter 传入）。
func NewOverviewSvc(db *gorm.DB, experts *expert.ExpertSvc, inventory *inventory.InventorySvc,
	credentials *credential.CredentialSvc, automations *automation.AutomationSvc, llm OverviewLLM) *OverviewSvc {
	return &OverviewSvc{db: db, store: repo.NewStore(db), experts: experts, inventory: inventory,
		credentials: credentials, automations: automations, llm: llm}
}

// SetLLMFunc 注入动态 LLM 形态查询（模型链热换装后总览页跟随；未注入=构造期快照）。
func (s *OverviewSvc) SetLLMFunc(fn func() OverviewLLM) { s.llmFn = fn }

// Aggregate 汇聚各面计数。DB 面（会话/审批）失败按错误上抛（库不可达时全站不可用，
// 降级无意义）；内存/文件面单面失败降级计 0 并记 degraded；洞察面（时延/质量/失败
// 归因/告警）失败返回 nil（前端整卡不渲染）。
// creator 语义（权限面 2026-09-29）：空 = admin 全量视角；非空 = 普通用户视角——
// 会话统计/用量/趋势/待审批全部按属主过滤，审计与资产健康是平台运营面直接不返回
// （之前全量透出，普通用户可读全系统 token 用量与凭证审计记录，越权在案）。
// days 聚合窗口（7/14/30 档位，非法值回落 7；批次一百五十八窗口化+同环比）。
func (s *OverviewSvc) Aggregate(ctx context.Context, creator string, days int) (*Overview, error) {
	// 批733：creator 参数即隔离事实源（空=admin 全量视角 → WithoutScope；非空 →
	// creator 桶）。生产面 handler ctx 已由中间件注入同值——双写同值无害。
	if creator == "" {
		ctx = tenant.WithoutScope(ctx)
	} else {
		ctx = tenant.NewContext(ctx, creator)
	}
	days = clampWindowDays(days)
	now := time.Now()
	out := &Overview{LLM: s.llm, WindowDays: days}
	if s.llmFn != nil {
		out.LLM = s.llmFn() // 模型链热换装跟随（settings 页保存后总览页即时反映）
	}

	// ── 会话状态分布（全量口径不变）──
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

	// ── 窗口用量 + 同环比（上一同长窗口）+ 趋势分桶（应用层按本地时区切日，§6.0）──
	dayStart := timex.BeginningOfDay(now)
	since := dayStart.AddDate(0, 0, -(days - 1))
	prevSince := since.AddDate(0, 0, -days)
	agg, err := repo.SumSessionUsageBetween(ctx, s.db, since, now, creator)
	if err != nil {
		return nil, err
	}
	prevAgg, err := repo.SumSessionUsageBetween(ctx, s.db, prevSince, since, creator)
	if err != nil {
		return nil, err
	}
	out.Usage = OverviewUsage{
		PromptTokens: agg.PromptTokens, CompletionTokens: agg.CompletionTokens,
		LLMCalls: agg.LLMCalls, CostUSD: agg.CostUSD, Sessions7d: agg.Sessions, Since: since,
		SessionsPrev: prevAgg.Sessions,
		TokensPrev:   prevAgg.PromptTokens + prevAgg.CompletionTokens,
		LLMCallsPrev: prevAgg.LLMCalls, CostUSDPrev: prevAgg.CostUSD,
	}

	// Today/诊断时长从趋势行内推导（实弹审计口径延续：buildTrend 已按同窗口拉行）。
	var today int
	out.Trend, today, out.Usage.DurationMin = buildTrend(ctx, s.db, since, now, creator, days)
	out.Sessions.Today = int64(today)

	// ── 窗口成功率 + 同环比（分母=终态成败，取消/在途不计）──
	winRows, err := repo.CountSessionsByStatusBetween(ctx, s.db, since, now, creator)
	if err != nil {
		return nil, err
	}
	prevRows, err := repo.CountSessionsByStatusBetween(ctx, s.db, prevSince, since, creator)
	if err != nil {
		return nil, err
	}
	out.Sessions.Completed, out.Sessions.SuccessRate = successRateOf(winRows)
	_, out.Sessions.SuccessRatePrev = successRateOf(prevRows)

	// 专家环节调用分布（TOP8；bq_case_step 与会话同库面，失败同上抛）
	out.AgentDist, err = repo.CountStepAgents(ctx, s.db, since, 8, creator)
	if err != nil {
		return nil, err
	}

	// ── 洞察面（单面失败 nil 卡隐藏；告警为平台面仅 admin 聚合）──
	out.Latency = s.latencyStats(ctx, since, creator)
	out.Quality = s.qualityStats(ctx, since, creator)
	out.Followups = s.followupStats(ctx, since, now, creator)
	out.Route = s.routeStats(ctx, since, creator)
	out.Failures = s.failureStats(ctx, since, out.Trend, creator)
	if creator == "" {
		out.Alerts = s.alertSummary(ctx, since)
	}

	// ── 待审批 ──
	pending, err := s.store.Approvals.Count(ctx, model.ApprovalPending, creator)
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
	if rows, err := s.credentials.List(ctx, identity.Viewer{Role: bianqueauth.RoleAdmin}); err == nil { // 平台资产计数与同卡其余项同口径（全量，非 viewer 视角）
		out.Assets.Credentials = int64(len(rows))
	} else {
		s.degrade(&out.Assets, "credentials")
	}
	if rows, err := s.automations.List(ctx, identity.Viewer{Role: bianqueauth.RoleAdmin}); err == nil { // 平台资产计数与同卡其余项同口径（全量 admin 视角；批次一百零六 List 接 Viewer）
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

// successRateOf 窗口状态行 → （终态会话数, 成功率 0-100）。取消/在途不计分母。
func successRateOf(rows []repo.StatusCount) (completed int64, rate float64) {
	var succ, fail int64
	for _, r := range rows {
		switch r.Status {
		case model.SessionSucceeded:
			succ = r.N
		case model.SessionFailed:
			fail = r.N
		}
	}
	completed = succ + fail
	if completed > 0 {
		rate = float64(succ) / float64(completed) * 100
	}
	return completed, rate
}

// buildTrend 近 N 天逐日趋势：预填全日补零，再按行累加（拉行上限 trendCap）。
// 逐日失败数与诊断时长（终态会话 UpdatedAt-CreatedAt 合计，分钟）从同一批行推导，
// 不二次查库。creator 非空时仅统计该属主会话（与 Aggregate 视角一致）。
func buildTrend(ctx context.Context, db *gorm.DB, since, now time.Time, creator string, days int) ([]OverviewTrendPoint, int, int64) {
	dayStart := timex.BeginningOfDay(now)
	today := 0
	var durationMin int64
	buckets := make(map[string]*OverviewTrendPoint, days)
	out := make([]OverviewTrendPoint, 0, days)
	for i := days - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("01-02")
		out = append(out, OverviewTrendPoint{Date: d})
		buckets[d] = &out[len(out)-1] // 指针必须指向切片元素；指向局部变量则累加丢失
	}
	rows, err := repo.ListSessionsSince(ctx, db, since, trendCap, creator)
	if err != nil {
		return out, 0, 0 // 趋势属展示面：拉行失败返回空桶（日期轴仍在），不拖垮总览
	}
	for _, r := range rows {
		p, ok := buckets[r.CreatedAt.Local().Format("01-02")]
		if !ok {
			continue
		}
		p.Sessions++
		p.Tokens += r.PromptTokens + r.CompletionTokens
		p.CostUSD += r.CostUSD
		switch r.Status {
		case model.SessionFailed:
			p.Failed++
		case model.SessionSucceeded, model.SessionCancelled:
			// 终态会话时长：UpdatedAt 为收尾时刻（gorm 每次行更新刷新）；负值防御
			if r.UpdatedAt.After(r.CreatedAt) {
				durationMin += int64(r.UpdatedAt.Sub(r.CreatedAt).Minutes())
			}
		}
		// Today 从趋势行内推导（砍掉同谓词的第二次全量聚合，实弹审计）
		if !r.CreatedAt.Local().Before(dayStart) {
			today++
		}
	}
	return out, today, durationMin
}

// ── 用量/成本报表（批次八十七，spec COMPETENCE_UPLIFT_SPEC §6；admin 视角）──

// UsageDailyRow 按日聚合行。
type UsageDailyRow struct {
	Date             string  `json:"date"`
	Sessions         int     `json:"sessions"`
	Failed           int     `json:"failed"`       // 逐日失败数（批次一百五十八）
	DurationMin      int64   `json:"duration_min"` // 终态会话时长合计分钟（诊断负荷）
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

// UsageTeamRow 按团队聚合行（挂团会话；个人会话不进此维度，批次一百五十八）。
type UsageTeamRow struct {
	Team             string  `json:"team"` // 团队名（无名字回落 slug）
	Sessions         int     `json:"sessions"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// UsageModelRow 按模型聚合行（llm_usage 事件 payload 解析）。
type UsageModelRow struct {
	Model            string  `json:"model"`
	Calls            int     `json:"calls"`
	AvgMS            int64   `json:"avg_ms"` // 平均调用耗时（duration_ms 均值）
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	// UnpricedCalls 未配价调用数（M5-A，llm_usage payload cost_unpriced=true）：与
	// 「显式配 0 单价的免费模型」严格区分——未配价模型的 CostUSD 缺失不代表免费。
	UnpricedCalls int64 `json:"unpriced_calls"`
}

// UsageReport 管理报表（daily 全量、creator/team/model 各 top 10）。
type UsageReport struct {
	Days        int               `json:"days"`
	GeneratedAt string            `json:"generated_at"`
	Daily       []UsageDailyRow   `json:"daily"`
	ByCreator   []UsageCreatorRow `json:"by_creator"`
	ByTeam      []UsageTeamRow    `json:"by_team"`
	ByModel     []UsageModelRow   `json:"by_model"`
	// UnpricedCalls 窗口内未配价调用总数（M5-A 口径：账目缺口必须显形，不伪造 $0）。
	UnpricedCalls int64 `json:"unpriced_calls"`
}

// UsageReport 聚合时间窗内的会话用量（按日/按 creator/按团队，源 bq_session 聚合列）与
// 模型调用（按 model，源 bq_event llm_usage payload）。聚合在 Go 侧做——双方言
// 零 SQL 分叉；窗口内有界（天数钳 1~90）。
func (s *OverviewSvc) UsageReport(ctx context.Context, days int, teamSlug string) (*UsageReport, error) {
	if days <= 0 || days > 90 {
		days = 7
	}
	since := time.Now().AddDate(0, 0, -days)
	sessions, err := repo.ListUsageSessionsSince(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	// 团队切片（批次二百四十四）：过滤先行再聚合——四维（daily/creator/team/model）
	// 全部收窄到该队会话；可见性闸在 handler（admin 任意/团队长本队）。
	if teamSlug != "" {
		filtered := sessions[:0:0]
		for _, r := range sessions {
			if r.TeamID == teamSlug {
				filtered = append(filtered, r)
			}
		}
		sessions = filtered
	}
	rep := &UsageReport{Days: days, GeneratedAt: time.Now().Format(time.RFC3339),
		Daily: []UsageDailyRow{}, ByCreator: []UsageCreatorRow{}, ByTeam: []UsageTeamRow{}, ByModel: []UsageModelRow{}}

	// 团队名映射（slug→显示名；一次拉全量小表）。
	teamNames := map[string]string{}
	if teams, err := repo.ListTeams(ctx, s.db); err == nil {
		for _, t := range teams {
			teamNames[t.Slug] = t.Name
		}
	}

	daily := map[string]*UsageDailyRow{}
	creators := map[string]*UsageCreatorRow{}
	teamAgg := map[string]*UsageTeamRow{}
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
		if r.Status == model.SessionFailed {
			d.Failed++
		}
		if r.Status != model.SessionCreated && r.Status != model.SessionRunning &&
			r.Status != model.SessionWaitingApproval && r.UpdatedAt.After(r.CreatedAt) {
			d.DurationMin += int64(r.UpdatedAt.Sub(r.CreatedAt).Minutes())
		}

		c, ok := creators[r.Creator]
		if !ok {
			c = &UsageCreatorRow{Creator: r.Creator}
			creators[r.Creator] = c
		}
		c.Sessions++
		c.PromptTokens += r.PromptTokens
		c.CompletionTokens += r.CompletionTokens
		c.CostUSD += r.CostUSD

		if r.TeamID != "" {
			t, ok := teamAgg[r.TeamID]
			if !ok {
				name := r.TeamID
				if teamNames[r.TeamID] != "" {
					name = teamNames[r.TeamID]
				}
				t = &UsageTeamRow{Team: name}
				teamAgg[r.TeamID] = t
			}
			t.Sessions++
			t.PromptTokens += r.PromptTokens
			t.CompletionTokens += r.CompletionTokens
			t.CostUSD += r.CostUSD
		}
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
	for _, t := range teamAgg {
		rep.ByTeam = append(rep.ByTeam, *t)
	}
	sort.Slice(rep.ByTeam, func(i, j int) bool {
		ti := rep.ByTeam[i].PromptTokens + rep.ByTeam[i].CompletionTokens
		tj := rep.ByTeam[j].PromptTokens + rep.ByTeam[j].CompletionTokens
		return ti > tj
	})
	if len(rep.ByTeam) > 10 {
		rep.ByTeam = rep.ByTeam[:10]
	}

	// 模型维：llm_usage 事件 payload（Go 侧解析，双方言零分叉）。
	events, err := repo.ListLLMUsageSince(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	models := map[string]*UsageModelRow{}
	// 有效耗时样本数（duration_ms>0 的调用数）：**均值的分母必须是有效样本数**，
	// 不是总调用数。
	//
	// 为什么：`duration_ms=0` 不是「耗时 0 毫秒」，是「**没采到耗时**」——
	// 上游流式路径缺起点（台账 §8.51.7）⇒ 生产侧逐次耗时恒为 0。累加时已跳过
	// 这类样本，但若求均值时仍除以总调用数 ⇒ 每一次「没采到」都把均值往下摊
	// ⇒ 均值被**系统性低估**，而且数字看着正常（察觉不到）。
	//
	// 何时会显形：上游修好后的**过渡窗口**里，统计窗内同时存在修前（0）与
	// 修后（真值）的调用——正是混合样本形态。
	//
	// 与分位面同口径：`latencyStats` 早就跳 0 样本并暴露样本数 ⇒ 两个面对同一份
	// 数据必须是同一个口径（否则同一个数两个说法）。
	durSamples := map[string]int64{}
	for _, ev := range events {
		var p struct {
			Model            string  `json:"model"`
			PromptTokens     int64   `json:"prompt_tokens"`
			CompletionTokens int64   `json:"completion_tokens"`
			DurationMS       int64   `json:"duration_ms"`
			CostUSD          float64 `json:"cost_usd"`
			CostUnpriced     bool    `json:"cost_unpriced"`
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
		m.CostUSD += p.CostUSD
		if p.CostUnpriced {
			m.UnpricedCalls++
			rep.UnpricedCalls++
		}
		if p.DurationMS > 0 {
			m.AvgMS += p.DurationMS
			durSamples[p.Model]++
		}
	}
	for _, m := range models {
		if n := durSamples[m.Model]; n > 0 {
			m.AvgMS /= n
		}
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

// OverviewFollowup 跟进率（批次一百八十九 R5 第一步）：窗口内成功会话中终报携带
// followups 的占比——「本轮结论未闭环」端到端信号，链级条件回边（R5 二步）拍板数据源。
type OverviewFollowup struct {
	Total        int64   `json:"total"`
	WithFollowup int64   `json:"with_followup"`
	Rate         float64 `json:"rate"` // 0-100
}

// followupStats 跟进率聚合（nil=取数失败卡隐藏，与 Latency/Quality 同韧性口径）。
func (s *OverviewSvc) followupStats(ctx context.Context, since, until time.Time, creator string) *OverviewFollowup {
	total, with, err := repo.CountSessionsFollowupBetween(ctx, s.db, since, until, creator)
	if err != nil {
		return nil
	}
	out := &OverviewFollowup{Total: total, WithFollowup: with}
	if total > 0 {
		out.Rate = float64(with) / float64(total) * 100
	}
	return out
}
