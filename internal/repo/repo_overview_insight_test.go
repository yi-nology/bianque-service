package repo

// 总览洞察面与用量报表的行为判定（覆盖率补齐批次）：
//
// 钉的是**取样方向与聚合口径**：
//  1. ListEventsByTypeSince 走 ASC（合议质量/失败归因逐条重放）；
//  2. ListLLMUsageSamplesSince 走 **DESC**（近偏置：大窗口下只取最近 cap 条，
//     p50/p95 用最近样本窗代表）——与同文件的 ASC 族方向相反，是易被改错的点；
//  3. creator 非空时经**会话属主子查询**过滤（bq_event 自身无属主列）；
//  4. 活动流只收录 ActivityTypes 白名单族（高频流式族不进活动流）；
//     ListActivityAfter 游标尾随 ASC 补帧；ListActivityRecent 先 DESC 取最近 N
//     条**再原地倒序成 ASC** 返回；
//  5. 告警按严重度 GROUP BY 计数；最近告警取最小列集 + id DESC；
//  6. 报表侧：SumSessionTokensByCreatorSince 是 prompt+completion 之和且按
//     creator 过滤；ListUsageSessionsSince 按 created_at ASC。

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedInsightEvent(t *testing.T, db *gorm.DB, sessionID, evType string, createdAt time.Time) *model.Event {
	t.Helper()
	e := &model.Event{SessionID: sessionID, Type: evType, Level: "info", Payload: MustPayload(map[string]any{"k": "v"}), CreatedAt: createdAt}
	if err := db.Create(e).Error; err != nil {
		t.Fatal(err)
	}
	return e
}

// 判据 1：按类型取事件的 ASC 序 + creator 属主过滤。
func TestListEventsByTypeSinceAscAndCreatorScope(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	if err := db.Create(&model.Session{SessionID: "s-alice", CaseID: "c", Creator: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s-bob", CaseID: "c", Creator: "bob"}).Error; err != nil {
		t.Fatal(err)
	}
	e1 := seedInsightEvent(t, db, "s-alice", "verdict_judged", base)
	e2 := seedInsightEvent(t, db, "s-alice", "verdict_judged", base.Add(time.Second))
	seedInsightEvent(t, db, "s-bob", "verdict_judged", base.Add(2*time.Second))
	seedInsightEvent(t, db, "s-alice", "other_type", base.Add(3*time.Second))

	all, err := ListEventsByTypeSince(ctx, db, "verdict_judged", base.Add(-time.Hour), 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("应只取指定类型: %d", len(all))
	}
	if all[0].ID != e1.ID || all[1].ID != e2.ID {
		t.Fatalf("应按 id 升序（ASC）: %+v", all)
	}
	mine, err := ListEventsByTypeSince(ctx, db, "verdict_judged", base.Add(-time.Hour), 50, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 2 {
		t.Fatalf("creator 过滤应只留本人会话事件: %d", len(mine))
	}
	for _, e := range mine {
		if e.SessionID != "s-alice" {
			t.Fatalf("creator 过滤越界: %+v", e)
		}
	}
}

// 判据 2：llm_usage 样本走 DESC（近偏置取最近 cap 条）。
func TestListLLMUsageSamplesSinceDescBias(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	var ids []uint64
	for i := 0; i < 4; i++ {
		e := seedInsightEvent(t, db, "s1", "llm_usage", base.Add(time.Duration(i)*time.Second))
		ids = append(ids, e.ID)
	}
	seedInsightEvent(t, db, "s1", "other", base)

	all, err := ListLLMUsageSamplesSince(ctx, db, base.Add(-time.Hour), 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 {
		t.Fatalf("应只取 llm_usage: %d", len(all))
	}
	if all[0].ID != ids[3] {
		t.Fatalf("样本应按 id 降序（近偏置取最近）: %+v", all)
	}
	// cap 截断后保留的应是**最近**的 cap 条
	capped, err := ListLLMUsageSamplesSince(ctx, db, base.Add(-time.Hour), 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(capped) != 2 || capped[0].ID != ids[3] {
		t.Fatalf("cap 应保留最近样本: %+v", capped)
	}
}

// 判据 3：告警严重度分组计数与最近告警取数。
func TestAlertSeverityCountAndRecentAlerts(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	mk := func(fp, severity string) {
		a := &model.Alert{Source: "alertmanager", Fingerprint: fp, StartsAt: base.Format(time.RFC3339),
			Severity: severity, Host: "h1", Title: "t", Status: "received", CreatedAt: base}
		if err := db.Create(a).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk("fp1", "critical")
	mk("fp2", "critical")
	mk("fp3", "warning")

	counts, err := CountAlertsBySeveritySince(ctx, db, base.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	bySeverity := map[string]int64{}
	for _, c := range counts {
		bySeverity[c.Severity] = c.N
	}
	if bySeverity["critical"] != 2 || bySeverity["warning"] != 1 {
		t.Fatalf("严重度计数应正确: %+v", counts)
	}
	recent, err := ListRecentAlerts(ctx, db, base.Add(-time.Hour), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 {
		t.Fatalf("limit 应生效: %d", len(recent))
	}
	if recent[0].Severity != "warning" {
		t.Fatalf("应按 id 降序（最近在前）: %+v", recent)
	}
}

// 判据 4：活动流的白名单族 + 游标尾随 + 最近回放倒序成 ASC。
func TestActivityStreamWhitelistCursorAndReplayOrder(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	if err := db.Create(&model.Session{SessionID: "s-alice", CaseID: "c", Creator: "alice", Title: "会话甲"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s-bob", CaseID: "c", Creator: "bob", Title: "会话乙"}).Error; err != nil {
		t.Fatal(err)
	}
	ev1 := seedInsightEvent(t, db, "s-alice", "session_created", base)
	ev2 := seedInsightEvent(t, db, "s-alice", "session_finished", base.Add(time.Second))
	seedInsightEvent(t, db, "s-bob", "session_created", base.Add(2*time.Second))
	seedInsightEvent(t, db, "s-alice", "text_delta", base.Add(3*time.Second)) // 高频流式族不入活动流

	rows, err := ListActivityAfter(ctx, db, 0, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("应只收白名单族事件（text_delta 不收）: %+v", rows)
	}
	if rows[0].ID != ev1.ID || rows[1].ID != ev2.ID {
		t.Fatalf("游标尾随应按 id 升序: %+v", rows)
	}
	if rows[0].Title != "会话甲" {
		t.Fatalf("应 join 出会话标题: %+v", rows[0])
	}
	// 游标：只取 id > after
	after, err := ListActivityAfter(ctx, db, ev1.ID, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 || after[0].ID != ev2.ID {
		t.Fatalf("游标尾随应只取 id>after: %+v", after)
	}
	// creator 过滤（非 admin 只收自己会话）
	mine, err := ListActivityAfter(ctx, db, 0, 50, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 2 {
		t.Fatalf("creator 过滤应只收本人会话活动: %+v", mine)
	}
	// 最近回放：先 DESC 取 N 再倒序成 ASC
	replay, err := ListActivityRecent(ctx, db, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(replay) != 3 {
		t.Fatalf("应返 3 条: %d", len(replay))
	}
	for i := 1; i < len(replay); i++ {
		if replay[i-1].ID >= replay[i].ID {
			t.Fatalf("回放应倒序成 ASC 返回: %+v", replay)
		}
	}
}

// 判据 5：报表侧取数与 token 预算汇总。
func TestUsageReportAggregations(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	for i, creator := range []string{"alice", "alice", "bob"} {
		s := &model.Session{
			SessionID: "s" + string(rune('a'+i)), CaseID: "c", Creator: creator,
			PromptTokens: 100, CompletionTokens: 50, LLMCalls: 2, CostUSD: 0.5,
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		}
		if err := db.Create(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows, err := ListUsageSessionsSince(ctx, db, base.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("应返 3 行: %d", len(rows))
	}
	if rows[0].Creator != "alice" || rows[2].Creator != "bob" {
		t.Fatalf("应按 created_at 升序: %+v", rows)
	}
	if rows[0].PromptTokens != 100 || rows[0].CompletionTokens != 50 {
		t.Fatalf("用量列应如实返回: %+v", rows[0])
	}

	total, err := SumSessionTokensByCreatorSince(ctx, db, "alice", base.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if total != 300 {
		t.Fatalf("alice 的 prompt+completion 合计应为 300: %d", total)
	}
	other, err := SumSessionTokensByCreatorSince(ctx, db, "bob", base.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if other != 150 {
		t.Fatalf("bob 的合计应为 150: %d", other)
	}
	none, err := SumSessionTokensByCreatorSince(ctx, db, "ghost", base.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if none != 0 {
		t.Fatalf("无数据应返 0: %d", none)
	}

	// llm_usage 事件按 id ASC 取回
	e1 := seedInsightEvent(t, db, "s0", "llm_usage", base)
	e2 := seedInsightEvent(t, db, "s0", "llm_usage", base.Add(time.Second))
	evs, err := ListLLMUsageSince(ctx, db, base.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].ID != e1.ID || evs[1].ID != e2.ID {
		t.Fatalf("llm_usage 应按 id 升序: %+v", evs)
	}
}
