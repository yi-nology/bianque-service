// OverviewSvc 聚合与 ApprovalSvc.List 单测（内存 SQLite）：
// 状态分布/7 日窗口/趋势分桶/待审批计数/资产面降级；审批列表 status 过滤与 total。
package service

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func newOverviewFixture(t *testing.T) (*OverviewSvc, *ApprovalSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.Approval{}, &model.Event{}, &model.CaseStep{},
		&model.Credential{}, &model.Automation{}, &model.ExpertToggle{}, &model.McpToggle{}); err != nil {
		t.Fatal(err)
	}
	// 空快照：专家/技能面走降级路径（degraded 留痕、计 0），仪表盘不失败
	store := &agents.SnapshotStore{}
	experts := NewExpertSvc(db, nil, store, t.TempDir(), 2)
	inventory := NewInventorySvc(store, nil, t.TempDir(), db, nil)
	creds := NewCredentialSvc(db, nil, nil, credentials.NewStore(db, nil, nil), nil, nil)
	autos := NewAutomationSvc(db, nil, nil, nil)
	return NewOverviewSvc(db, experts, inventory, creds, autos, OverviewLLM{Mock: true, Model: "mock-model"}), NewApprovalSvc(db, nil, time.Minute, "test-secret"), db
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
	must(repo.CreateApproval(context.Background(), db, &model.Approval{
		ApprovalID: "ap-pending", CaseID: "c1", SessionID: "s1", Status: "pending",
		PlanReport: []byte(`{}`), PlanHash: "h1", RiskLevel: 3, ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}))
	must(repo.CreateApproval(context.Background(), db, &model.Approval{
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

	out, err := ov.Aggregate(context.Background(), "")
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
	ctx := context.Background()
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
	ctx := context.Background()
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

	out, err := ov.Aggregate(ctx, "u1")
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
