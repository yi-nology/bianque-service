// OverviewSvc 聚合与 ApprovalSvc.List 单测（内存 SQLite）：
// 状态分布/7 日窗口/趋势分桶/待审批计数/资产面降级；审批列表 status 过滤与 total。
package overview

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
	"git.enjoye.top/enjoydream/bianque/internal/service/automation"
	"git.enjoye.top/enjoydream/bianque/internal/service/credential"
	"git.enjoye.top/enjoydream/bianque/internal/service/expert"
	"git.enjoye.top/enjoydream/bianque/internal/service/inventory"
	"github.com/oekit/gormx/tenant"
)

// tenantCtx 测试用显式 Default 租户桶 ctx。gormx v0.22 起 ctx 无租户声明即
// fail-closed（ErrNoTenant），不再静默回落 Default 桶——本包夹具挂
// EnableCreatorScope，裸 ctx 的种子写入/服务调用改显式桶声明，可观察语义与旧
// 「裸 ctx=default 桶」等价；生产路径由 auth 中间件注入真实桶，不受影响。
func tenantCtx() context.Context { return tenant.NewContext(context.Background(), tenant.Default) }

func newOverviewFixture(t *testing.T) (*OverviewSvc, *approval.ApprovalSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.Approval{}, &model.Event{}, &model.CaseStep{},
		&model.Credential{}, &model.Automation{}, &model.ExpertToggle{}, &model.McpToggle{}, &model.Team{}, &model.Alert{}); err != nil {
		t.Fatal(err)
	}
	repo.EnableCreatorScope(db) // 批733：待审批过滤已收编谓词，夹具挂真实回调
	// 空快照：专家/技能面走降级路径（degraded 留痕、计 0），仪表盘不失败
	store := &agents.SnapshotStore{}
	experts := expert.NewExpertSvc(db, nil, store, t.TempDir(), 2)
	inventory := inventory.NewInventorySvc(store, nil, t.TempDir(), db, nil)
	creds := credential.NewCredentialSvc(db, nil, nil, credentials.NewStore(db, nil, nil), nil, nil)
	autos := automation.NewAutomationSvc(db, nil, nil, nil)
	// 返回的 db 句柄兜底 Default 桶：测试里的直写 db.Create（不经显式 ctx 的服务
	// 面）在 gormx v0.22 fail-closed 下裸 ctx 即 ErrNoTenant，声明后与旧「裸
	// ctx=default 桶」语义等价；显式 WithContext 的调用不受影响。
	db = db.WithContext(tenantCtx())
	return NewOverviewSvc(db, experts, inventory, creds, autos, OverviewLLM{Mock: true, Model: "mock-model"}), approval.NewApprovalSvc(db, nil, time.Minute, "test-secret"), db
}

func seedSession(t *testing.T, db *gorm.DB, status string, created time.Time, prompt, completion int64, cost float64) {
	t.Helper()
	s := &model.Session{
		SessionID: "s-" + status + "-" + created.Format("0102150405"), CaseID: "c-" + created.Format("0102150405"),
		Status: status, PromptTokens: prompt, CompletionTokens: completion, CostUSD: cost,
		CreatedAt: created, UpdatedAt: created,
	}
	if err := db.Create(s).Error; err != nil {
		t.Fatal(err)
	}
}

func TestOverviewAggregate(t *testing.T) {
	ov, approvals, db := newOverviewFixture(t)
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	// 今日中点：恒落在「今日」内且不过未来——种子若用 now-1h/-2h，跨午夜运行（0-2 点）
	// 会退化成昨日，Today 断言必挂（2026-09-14 实弹踩坑）。
	todayMid := dayStart.Add(time.Since(dayStart) / 2)

	seedSession(t, db, "running", todayMid, 100, 50, 0.01)
	seedSession(t, db, "succeeded", todayMid, 200, 100, 0.02)
	seedSession(t, db, "succeeded", dayStart.Add(-25*time.Hour), 400, 200, 0.04) // 昨日（7 日窗口内）
	seedSession(t, db, "failed", dayStart.AddDate(0, 0, -9), 9999, 9999, 9.99)   // 窗口外
	seedSession(t, db, "waiting_approval", now, 10, 5, 0)

	// 一张待批单 + 一张已批单 + 一条审计事件
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(repo.CreateApproval(tenantCtx(), db, &model.Approval{
		ApprovalID: "ap-pending", CaseID: "c1", SessionID: "s1", Status: "pending",
		PlanReport: []byte(`{}`), PlanHash: "h1", RiskLevel: 3, ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}))
	must(repo.CreateApproval(tenantCtx(), db, &model.Approval{
		ApprovalID: "ap-ok", CaseID: "c2", SessionID: "s2", Status: "approved",
		PlanReport: []byte(`{}`), PlanHash: "h2", RiskLevel: 1, ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}))
	must(db.Create(&model.Event{SessionID: "s1", Type: "test_audit", Level: "info", Payload: []byte(`{}`), CreatedAt: now}).Error)

	// 专家环节分布：specialists/io-analysis×2（一条在窗口外不计）、specialists/memory-analysis×1
	for _, st := range []model.CaseStep{
		{CaseID: "c1", SessionID: "s1", AgentSlug: "specialists/io-analysis", CreatedAt: now},
		{CaseID: "c1", SessionID: "s1", AgentSlug: "specialists/io-analysis", CreatedAt: now},
		{CaseID: "c2", SessionID: "s2", AgentSlug: "specialists/memory-analysis", CreatedAt: now},
		{CaseID: "c3", SessionID: "s9", AgentSlug: "specialists/io-analysis", CreatedAt: dayStart.AddDate(0, 0, -9)},
	} {
		must(db.Create(&st).Error)
	}

	out, err := ov.Aggregate(tenantCtx(), "", 7)
	if err != nil {
		t.Fatal(err)
	}

	if out.Sessions.Total != 5 {
		t.Fatalf("Total = %d, want 5", out.Sessions.Total)
	}
	if out.Sessions.Active != 1 || out.Sessions.WaitingApproval != 1 || out.Sessions.Succeeded != 2 || out.Sessions.Failed != 1 {
		t.Fatalf("状态分布不符: %+v", out.Sessions)
	}
	if out.Sessions.Today != 3 { // running + succeeded + waiting_approval（均今日，种子锚今日中点）
		t.Fatalf("Today = %d, want 3", out.Sessions.Today)
	}
	// 7 日窗口：4 条（窗口外 failed 不计），tokens = 100+50+200+100+400+200+10+5
	if out.Usage.Sessions7d != 4 {
		t.Fatalf("Sessions7d = %d, want 4", out.Usage.Sessions7d)
	}
	if want := int64(1065); out.Usage.PromptTokens+out.Usage.CompletionTokens != want {
		t.Fatalf("7 日 tokens = %d, want %d", out.Usage.PromptTokens+out.Usage.CompletionTokens, want)
	}
	// 窗口可靠性（批次一百五十八）：窗口内终态 = 2 成功（今日+昨日）+ 0 失败（failed 在-9d=上一窗）
	// → completed=2、成功率 100%；上一窗含那条 failed → prev 有 1 条会话但成功率为 0
	if out.Sessions.Completed != 2 || out.Sessions.SuccessRate != 100 {
		t.Fatalf("窗口成功率不符: completed=%d rate=%.1f", out.Sessions.Completed, out.Sessions.SuccessRate)
	}
	if out.Usage.SessionsPrev != 1 || out.WindowDays != 7 {
		t.Fatalf("窗口/同环比字段不符: window=%d prev=%d", out.WindowDays, out.Usage.SessionsPrev)
	}
	if out.ApprovalsPending != 1 {
		t.Fatalf("ApprovalsPending = %d, want 1", out.ApprovalsPending)
	}
	// 趋势：7 桶、今日桶含今日 2 会话
	if len(out.Trend) != 7 {
		t.Fatalf("Trend len = %d, want 7", len(out.Trend))
	}
	today := now.Format("01-02")
	var todayPt *OverviewTrendPoint
	for i := range out.Trend {
		if out.Trend[i].Date == today {
			todayPt = &out.Trend[i]
		}
	}
	if todayPt == nil || todayPt.Sessions != 3 {
		t.Fatalf("今日趋势桶缺失或计数错: %+v", out.Trend)
	}
	// 专家调用分布：降序 TOP、窗口外不计
	if len(out.AgentDist) != 2 || out.AgentDist[0].Agent != "specialists/io-analysis" || out.AgentDist[0].N != 2 {
		t.Fatalf("AgentDist = %+v", out.AgentDist)
	}
	// 空快照降级：experts/skills/mcp 三面都依赖引擎快照 → 留痕计 0；凭证/自动化/审计正常
	if len(out.Assets.Degraded) != 3 || out.Assets.Degraded[0] != "experts" || out.Assets.Degraded[1] != "skills" || out.Assets.Degraded[2] != "mcp" {
		t.Fatalf("Degraded = %v, want [experts skills mcp]", out.Assets.Degraded)
	}
	if len(out.RecentAudit) != 1 || out.RecentAudit[0].Type != "test_audit" {
		t.Fatalf("RecentAudit = %+v", out.RecentAudit)
	}

	_ = approvals
}

func TestApprovalListFilterAndTotal(t *testing.T) {
	_, approvals, db := newOverviewFixture(t)
	ctx := tenantCtx()
	now := time.Now()
	for _, a := range []model.Approval{
		{ApprovalID: "p1", CaseID: "c", SessionID: "s", Status: "pending", PlanReport: []byte(`{}`), PlanHash: "h1", ExpiresAt: now.Add(time.Hour), CreatedAt: now.Add(-3 * time.Hour)},
		{ApprovalID: "p2", CaseID: "c", SessionID: "s", Status: "pending", PlanReport: []byte(`{}`), PlanHash: "h2", ExpiresAt: now.Add(time.Hour), CreatedAt: now.Add(-time.Hour)},
		{ApprovalID: "r1", CaseID: "c", SessionID: "s", Status: "rejected", PlanReport: []byte(`{}`), PlanHash: "h3", ExpiresAt: now.Add(time.Hour), CreatedAt: now},
	} {
		if err := repo.CreateApproval(ctx, db, &a); err != nil {
			t.Fatal(err)
		}
	}

	rows, total, err := approvals.List(ctx, "pending", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("pending: total=%d len=%d, want 2/2", total, len(rows))
	}
	if rows[0].ApprovalID != "p2" { // 新→旧
		t.Fatalf("排序错: 首行 %s, want p2", rows[0].ApprovalID)
	}

	_, total, err = approvals.List(ctx, "", "", 1, 0) // 全部 + 分页
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("全部 total = %d, want 3", total)
	}
	rows, _, err = approvals.List(ctx, "", "", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ApprovalID != "p2" {
		t.Fatalf("offset=1 应取第二新 p2, got %+v", rows)
	}
}

// 普通用户视角（creator 非空）：统计/用量/趋势/待审批按属主过滤；审计与资产健康
// 运营面不返回（2026-09-29 权限面收口——此前普通用户可读全系统 token 用量与凭证审计）。
func TestOverviewAggregateViewerScope(t *testing.T) {
	ov, _, db := newOverviewFixture(t)
	ctx := tenantCtx()
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayMid := dayStart.Add(time.Since(dayStart) / 2)

	for _, s := range []model.Session{
		{SessionID: "sv-u1", CaseID: "cv-u1", Status: model.SessionSucceeded, Creator: "u1",
			PromptTokens: 100, CompletionTokens: 50, CostUSD: 0.01, CreatedAt: todayMid, UpdatedAt: todayMid},
		{SessionID: "sv-u2", CaseID: "cv-u2", Status: model.SessionSucceeded, Creator: "u2",
			PromptTokens: 9000, CompletionTokens: 9000, CostUSD: 9.9, CreatedAt: todayMid, UpdatedAt: todayMid},
	} {
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []model.Approval{
		{ApprovalID: "av-u1", CaseID: "c1", SessionID: "sv-u1", Status: "pending", CreatedBy: "u1",
			PlanReport: []byte(`{}`), PlanHash: "hv1", ExpiresAt: now.Add(time.Hour), CreatedAt: now},
		{ApprovalID: "av-u2", CaseID: "c2", SessionID: "sv-u2", Status: "pending", CreatedBy: "u2",
			PlanReport: []byte(`{}`), PlanHash: "hv2", ExpiresAt: now.Add(time.Hour), CreatedAt: now},
	} {
		if err := repo.CreateApproval(ctx, db, &a); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.CaseStep{CaseID: "cv-u1", SessionID: "sv-u1", AgentSlug: "specialists/io-analysis", CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.CaseStep{CaseID: "cv-u2", SessionID: "sv-u2", AgentSlug: "specialists/io-analysis", CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Event{SessionID: "sv-u1", Type: "test_audit", Level: "info", Payload: []byte(`{}`), CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}

	out, err := ov.Aggregate(ctx, "u1", 7)
	if err != nil {
		t.Fatal(err)
	}
	if out.Sessions.Total != 1 || out.Sessions.Succeeded != 1 {
		t.Fatalf("属主过滤失效: %+v", out.Sessions)
	}
	if out.Usage.Sessions7d != 1 || out.Usage.PromptTokens != 100 {
		t.Fatalf("用量未按属主过滤: %+v", out.Usage)
	}
	if out.ApprovalsPending != 1 {
		t.Fatalf("待审批未按提审人过滤: %d", out.ApprovalsPending)
	}
	if len(out.AgentDist) != 1 || out.AgentDist[0].N != 1 {
		t.Fatalf("专家分布未按属主过滤: %+v", out.AgentDist)
	}
	if len(out.RecentAudit) != 0 || out.Assets.ExpertsTotal != 0 {
		t.Fatalf("运营面应对普通用户置空: audit=%d assets=%+v", len(out.RecentAudit), out.Assets)
	}
}

// 窗口化与同环比（批次一百五十八）：14 天档位、上一同长窗口用量对照、非法天数回落。
func TestOverviewAggregateWindowDeltas(t *testing.T) {
	ov, _, db := newOverviewFixture(t)
	ctx := tenantCtx()
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayMid := dayStart.Add(time.Since(dayStart) / 2)

	seed := func(id, status string, created time.Time, cost float64) {
		t.Helper()
		if err := db.Create(&model.Session{SessionID: id, CaseID: "c-" + id, Status: status,
			PromptTokens: 100, CompletionTokens: 100, CostUSD: cost,
			CreatedAt: created, UpdatedAt: created}).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed("wd-a", model.SessionSucceeded, todayMid, 1.0)                       // 当前 14 日窗
	seed("wd-b", model.SessionFailed, todayMid, 0.5)                          // 当前窗失败
	seed("wd-prev", model.SessionSucceeded, dayStart.AddDate(0, 0, -20), 2.0) // 上一 14 日窗 [D-28, D-14)
	seed("wd-old", model.SessionSucceeded, dayStart.AddDate(0, 0, -40), 9.0)  // 两窗之外

	out, err := ov.Aggregate(ctx, "", 14)
	if err != nil {
		t.Fatal(err)
	}
	if out.WindowDays != 14 || len(out.Trend) != 14 {
		t.Fatalf("14 日档位不符: window=%d trend=%d", out.WindowDays, len(out.Trend))
	}
	// 同环比：当前窗 cost 1.5 / prev 窗 cost 2.0（-40d 不进任何窗）
	if out.Usage.CostUSDPrev != 2.0 || out.Usage.SessionsPrev != 1 || out.Usage.TokensPrev != 200 {
		t.Fatalf("上一窗同环比不符: %+v", out.Usage)
	}
	// 窗口成功率：2 终态 1 成 1 败 → 50%；上一窗全成 → 100%
	if out.Sessions.Completed != 2 || out.Sessions.SuccessRate != 50 || out.Sessions.SuccessRatePrev != 100 {
		t.Fatalf("成功率同环比不符: %+v", out.Sessions)
	}
	// 非法档位回落 7
	out7, err := ov.Aggregate(ctx, "", 99)
	if err != nil {
		t.Fatal(err)
	}
	if out7.WindowDays != 7 || len(out7.Trend) != 7 {
		t.Fatalf("非法天数应回落 7: window=%d", out7.WindowDays)
	}
}

// 洞察面（批次一百五十八）：时延分位/合议质量/失败归因/告警汇总 + 属主过滤。
func TestOverviewInsightFaces(t *testing.T) {
	ov, _, db := newOverviewFixture(t)
	ctx := tenantCtx()
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayMid := dayStart.Add(time.Since(dayStart) / 2)

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// 两条会话（u1 属主一条，admin 视角全量）
	must(db.Create(&model.Session{SessionID: "ins-u1", CaseID: "c1", Status: model.SessionFailed,
		Creator: "u1", CreatedAt: todayMid, UpdatedAt: todayMid}).Error)
	must(db.Create(&model.Session{SessionID: "ins-adm", CaseID: "c2", Status: model.SessionSucceeded,
		CreatedAt: todayMid, UpdatedAt: todayMid}).Error)

	// llm_usage 时延样本（u1: 100/300，admin 会话: 200/400）→ 全量 p50=200/p95=400
	for _, d := range []struct {
		sid string
		ms  int64
	}{
		{"ins-u1", 100}, {"ins-u1", 300}, {"ins-adm", 200}, {"ins-adm", 400},
	} {
		must(db.Create(&model.Event{SessionID: d.sid, Type: "llm_usage", Level: "info",
			Payload: []byte(`{"duration_ms":` + fmtInt(d.ms) + `,"model":"gpt-x"}`), CreatedAt: now}).Error)
	}
	// 合议：高置信 adopt / dispute 冲突 / skipped 各一
	for _, p := range []string{
		`{"stances":[{"agent":"a","stance":"adopt"}],"confidence":"high"}`,
		`{"stances":[{"agent":"b","stance":"dispute"}],"confidence":"low"}`,
		`{"skipped":"judge_error"}`,
	} {
		must(db.Create(&model.Event{SessionID: "ins-adm", Type: "verdict_judged", Level: "info",
			Payload: []byte(p), CreatedAt: now}).Error)
	}
	// 失败归因：budget/timeout/other 三桶 + 一条成功收尾（不计）
	for _, p := range []string{
		`{"error":"session budget exhausted"}`,
		`{"error":"LLM call timed out after 30s"}`,
		`{"error":"something weird happened"}`,
		`{"status":"completed"}`,
	} {
		must(db.Create(&model.Event{SessionID: "ins-adm", Type: "session_finished", Level: "error",
			Payload: []byte(p), CreatedAt: now}).Error)
	}
	// 告警：critical×1 + warning×2
	for i, sev := range []string{"critical", "warning", "warning"} {
		must(db.Create(&model.Alert{Source: "alertmanager", Fingerprint: fmt.Sprintf("fp-%d", i),
			Severity: sev, Host: "h1", Title: "告警 " + sev, Status: "session_created",
			SessionID: "ins-adm", CreatedAt: now}).Error)
	}

	out, err := ov.Aggregate(ctx, "", 7)
	if err != nil {
		t.Fatal(err)
	}
	if out.Latency == nil || out.Latency.P50MS != 200 || out.Latency.P95MS != 400 || out.Latency.Samples != 4 {
		t.Fatalf("时延分位不符: %+v", out.Latency)
	}
	if out.Quality == nil || out.Quality.Total != 3 || out.Quality.Skipped != 1 ||
		out.Quality.Conflicts != 1 || out.Quality.HighConfidence != 1 {
		t.Fatalf("合议质量不符: %+v", out.Quality)
	}
	if out.Failures == nil || out.Failures.Total != 3 || len(out.Failures.Buckets) != 3 {
		t.Fatalf("失败归因不符: %+v", out.Failures)
	}
	bucketOf := func(k string) int64 {
		for _, b := range out.Failures.Buckets {
			if b.Key == k {
				return b.N
			}
		}
		return -1
	}
	if bucketOf("budget") != 1 || bucketOf("timeout") != 1 || bucketOf("other") != 1 {
		t.Fatalf("归因分桶不符: %+v", out.Failures.Buckets)
	}
	if len(out.Failures.Daily) != 7 { // 与趋势同日期轴
		t.Fatalf("失败逐日曲线轴长 %d, want 7", len(out.Failures.Daily))
	}
	if out.Alerts == nil || out.Alerts.Total != 3 || out.Alerts.Critical != 1 || out.Alerts.Warning != 2 || len(out.Alerts.Recent) != 3 {
		t.Fatalf("告警汇总不符: %+v", out.Alerts)
	}

	// 属主视角：insights 只算自己会话的事件；告警是平台面不返回
	outU, err := ov.Aggregate(ctx, "u1", 7)
	if err != nil {
		t.Fatal(err)
	}
	if outU.Latency == nil || outU.Latency.Samples != 2 || outU.Latency.P50MS != 100 {
		t.Fatalf("属主时延样本未过滤: %+v", outU.Latency)
	}
	if outU.Quality == nil || outU.Quality.Total != 0 {
		t.Fatalf("属主合议样本未过滤: %+v", outU.Quality)
	}
	if outU.Alerts != nil {
		t.Fatalf("告警平台面不应对普通用户返回: %+v", outU.Alerts)
	}
}

// 报表扩展（批次一百五十八）：团队段聚合/逐日失败与时长/模型均耗时与成本。
func TestUsageReportTeamsDurationAndModel(t *testing.T) {
	ov, _, db := newOverviewFixture(t)
	ctx := tenantCtx()
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayMid := dayStart.Add(time.Since(dayStart) / 2)

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&model.Team{Slug: "team-a", Name: "Team A"}).Error)
	must(db.Create(&model.Team{Slug: "team-b", Name: "Team B"}).Error)

	seed := func(id, team, status string, dur time.Duration) {
		t.Helper()
		if err := db.Create(&model.Session{SessionID: id, CaseID: "c-" + id, Status: status,
			TeamID: team, PromptTokens: 10, CompletionTokens: 10, CostUSD: 0.01,
			CreatedAt: todayMid, UpdatedAt: todayMid.Add(dur)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed("ur-a1", "team-a", model.SessionSucceeded, 30*time.Minute)
	seed("ur-a2", "team-a", model.SessionFailed, 10*time.Minute)
	seed("ur-b1", "team-b", model.SessionSucceeded, 5*time.Minute)
	seed("ur-p", "", model.SessionSucceeded, time.Minute) // 个人会话不进团队段

	for _, ms := range []int64{100, 300} {
		must(db.Create(&model.Event{SessionID: "ur-a1", Type: "llm_usage", Level: "info",
			Payload:   []byte(`{"model":"gpt-x","prompt_tokens":1,"completion_tokens":1,"duration_ms":` + fmtInt(ms) + `,"cost_usd":0.15}`),
			CreatedAt: now}).Error)
	}
	// M5-A：未配价调用必须显形（cost_unpriced=true），不得与「免费模型（显式 0 单价）」混淆。
	must(db.Create(&model.Event{SessionID: "ur-a1", Type: "llm_usage", Level: "info",
		Payload:   []byte(`{"model":"mystery-model","prompt_tokens":2,"completion_tokens":2,"duration_ms":0,"cost_unpriced":true}`),
		CreatedAt: now}).Error)

	rep, err := ov.UsageReport(ctx, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.ByTeam) != 2 {
		t.Fatalf("团队段行数 %d, want 2: %+v", len(rep.ByTeam), rep.ByTeam)
	}
	teamOf := func(name string) *UsageTeamRow {
		for i := range rep.ByTeam {
			if rep.ByTeam[i].Team == name {
				return &rep.ByTeam[i]
			}
		}
		return nil
	}
	ta := teamOf("Team A") // 显示名映射
	if ta == nil || ta.Sessions != 2 || ta.PromptTokens != 20 {
		t.Fatalf("Team A 聚合不符: %+v", ta)
	}
	if teamOf("Team B") == nil {
		t.Fatalf("Team B 缺失: %+v", rep.ByTeam)
	}
	if len(rep.Daily) == 0 {
		t.Fatal("按日段缺失")
	}
	lastDay := rep.Daily[len(rep.Daily)-1]
	if lastDay.Sessions != 4 || lastDay.Failed != 1 || lastDay.DurationMin < 40 { // 30+10+5，个人 1min 不计？计（终态成功）→ ≥40 断言取下界
		t.Fatalf("按日扩展列不符: %+v", lastDay)
	}
	if len(rep.ByModel) != 2 {
		t.Fatalf("模型段行数=%d want 2（gpt-x + 未配价 mystery）: %+v", len(rep.ByModel), rep.ByModel)
	}
	var gpt, mystery *UsageModelRow
	for i := range rep.ByModel {
		switch rep.ByModel[i].Model {
		case "gpt-x":
			gpt = &rep.ByModel[i]
		case "mystery-model":
			mystery = &rep.ByModel[i]
		}
	}
	if gpt == nil || gpt.AvgMS != 200 || gpt.CostUSD < 0.29 || gpt.UnpricedCalls != 0 {
		t.Fatalf("已计价模型行不符: %+v", gpt)
	}
	if rep.UnpricedCalls != 1 || mystery == nil || mystery.UnpricedCalls != 1 || mystery.CostUSD != 0 {
		t.Fatalf("未配价口径不符（total=%d row=%+v）——缺口必须显形且不得伪造 $0", rep.UnpricedCalls, mystery)
	}
}

// 活动流查询（批次一百五十八）：类型白名单过滤 + 属主过滤 + 游标尾随 + 回放倒序。
func TestOverviewActivityFeed(t *testing.T) {
	_, _, db := newOverviewFixture(t)
	ctx := tenantCtx()
	now := time.Now()

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&model.Session{SessionID: "act-u", CaseID: "c1", Status: model.SessionRunning,
		Creator: "u1", Title: "u1 的会话", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.Create(&model.Session{SessionID: "act-v", CaseID: "c2", Status: model.SessionRunning,
		Creator: "u2", Title: "u2 的会话", CreatedAt: now, UpdatedAt: now}).Error)

	seed := func(sid, typ string) {
		t.Helper()
		must(db.Create(&model.Event{SessionID: sid, Type: typ, Level: "info",
			Payload: []byte(`{}`), CreatedAt: now}).Error)
	}
	seed("act-u", "session_created")
	seed("act-u", "tool_call") // 白名单外：不进活动流
	seed("act-u", "session_finished")
	seed("act-v", "session_created")
	seed("act-v", "verdict_judged")

	all, err := repo.ListActivityAfter(ctx, db, 0, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 {
		t.Fatalf("活动流行数 %d, want 4（tool_call 被滤）: %+v", len(all), all)
	}
	u1, err := repo.ListActivityAfter(ctx, db, 0, 50, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(u1) != 2 || u1[0].Title != "u1 的会话" {
		t.Fatalf("属主活动流不符: %+v", u1)
	}
	// 游标尾随：skip 首条
	rest, err := repo.ListActivityAfter(ctx, db, all[0].ID, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 3 {
		t.Fatalf("游标尾随行数 %d, want 3", len(rest))
	}
	// 回放：最近 2 条倒序返回（ASC）
	recent, err := repo.ListActivityRecent(ctx, db, 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 || recent[0].ID >= recent[1].ID {
		t.Fatalf("回放排序不符: %+v", recent)
	}
}

func TestClassifyFailure(t *testing.T) {
	cases := map[string]string{
		"session budget exhausted":              "budget",
		"会话预算耗尽":                                "budget",
		"LLM call timed out after 30s":          "timeout",
		"context deadline exceeded":             "timeout",
		"api request failed with 429":           "rate_limit",
		"401 unauthorized: bad api key":         "auth",
		"mcp server tool exec failed":           "tool_mcp",
		"dial tcp 10.0.0.1: connection refused": "network",
		"openai model completion error":         "llm",
		"某种未知错误":                                "other",
	}
	for in, want := range cases {
		if got := classifyFailure(in); got != want {
			t.Fatalf("classifyFailure(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestPercentile(t *testing.T) {
	sorted := []int64{10, 20, 30, 40}
	if got := percentile(sorted, 50); got != 20 {
		t.Fatalf("p50 = %d, want 20", got)
	}
	if got := percentile(sorted, 95); got != 40 {
		t.Fatalf("p95 = %d, want 40", got)
	}
	if got := percentile(sorted, 100); got != 40 {
		t.Fatalf("p100 = %d, want 40", got)
	}
	if got := percentile(nil, 50); got != 0 {
		t.Fatalf("空样本 p50 = %d, want 0", got)
	}
}

// fmtInt 测试辅助（payload JSON 拼接）。
func fmtInt(n int64) string {
	return strconv.FormatInt(n, 10)
}
