// 效能报表口径测试（M5-B1）：分桶（日/周/月）、成功率分母（仅已结算）、
// 人工决策（排除 system_policy）、耗时仅采终态、取消独立计数不伪装成功。
package overview

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestEfficiencyReportBucketsAndCaliber(t *testing.T) {
	ov, _, db := newOverviewFixture(t)
	now := time.Now()
	base := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
	today, yest, old := base, base.AddDate(0, 0, -1), base.AddDate(0, 0, -8)

	seed := func(id, status string, at time.Time, dur time.Duration, tokens int64, cost float64) {
		t.Helper()
		if err := db.Create(&model.Session{
			SessionID: id, CaseID: "c-" + id, Status: status,
			PromptTokens: tokens, CompletionTokens: 0, CostUSD: cost,
			CreatedAt: at, UpdatedAt: at.Add(dur),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed("e1", model.SessionSucceeded, today, 10*time.Minute, 100, 0.10)
	seed("e2", model.SessionFailed, today, 5*time.Minute, 50, 0.05)
	seed("e3", model.SessionCancelled, today, 3*time.Minute, 10, 0) // 取消：不进成功率分母、不计耗时
	seed("e4", model.SessionSucceeded, yest, 7*time.Minute, 20, 0)
	seed("e5", model.SessionSucceeded, old, 2*time.Minute, 5, 0)

	decide := func(id, by string, at time.Time) {
		t.Helper()
		da := at
		if err := db.Create(&model.Approval{
			ApprovalID: id, PlanReport: []byte(`{}`), PlanHash: "h-" + id,
			RequestType: "tune", RiskLevel: 2, Status: model.ApprovalApproved,
			DecidedBy: by, DecidedAt: &da, CreatedAt: at,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	decide("a1", "alice", today)
	decide("a2", "system_policy", today) // 系统代批 ≠ 人工
	decide("a3", "bob", yest)
	// 未决策（decided_at nil）不计
	if err := db.Create(&model.Approval{ApprovalID: "a4", PlanReport: []byte(`{}`), PlanHash: "h-a4",
		RequestType: "tune", RiskLevel: 2, Status: model.ApprovalPending, CreatedAt: today}).Error; err != nil {
		t.Fatal(err)
	}

	rep, err := ov.EfficiencyReport(context.Background(), 30, "day")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Buckets) != 3 {
		t.Fatalf("日分桶数=%d want 3: %+v", len(rep.Buckets), rep.Buckets)
	}
	// 今日桶
	var tb *EfficiencyBucket
	for i := range rep.Buckets {
		if rep.Buckets[i].Bucket == today.Format("2006-01-02") {
			tb = &rep.Buckets[i]
		}
		if len(rep.Buckets[i].Bucket) != 10 {
			t.Fatalf("日桶键形态不符: %q", rep.Buckets[i].Bucket)
		}
	}
	if tb == nil || tb.Sessions != 3 || tb.Succeeded != 1 || tb.Failed != 1 || tb.Cancelled != 1 ||
		tb.SuccessRate != 50 || tb.ManualDecisions != 1 || tb.AvgDurationMin != 7 || tb.Tokens != 160 {
		t.Fatalf("今日桶口径不符: %+v", tb)
	}
	if rep.Totals.Sessions != 5 || rep.Totals.Succeeded != 3 || rep.Totals.Failed != 1 ||
		rep.Totals.Cancelled != 1 || rep.Totals.ManualDecisions != 2 {
		t.Fatalf("总计口径不符: %+v", rep.Totals)
	}
	// 成功率分母=已结算（3 succ / (3+1)）——取消既不加分母也不并入成功
	if rep.Totals.SuccessRate < 74.9 || rep.Totals.SuccessRate > 75.1 {
		t.Fatalf("总成功率=%v want 75（仅已结算分母）", rep.Totals.SuccessRate)
	}
	// 平均耗时=终态 (10+5+7+2)/4 = 6（取消的 3min 不计）
	if rep.Totals.AvgDurationMin != 6 {
		t.Fatalf("总平均耗时=%d want 6（只采终态）", rep.Totals.AvgDurationMin)
	}

	// 周桶：today/yest 同 ISO 周，8 天前落上一周 ⇒ 2 桶
	wrep, err := ov.EfficiencyReport(context.Background(), 30, "week")
	if err != nil {
		t.Fatal(err)
	}
	if len(wrep.Buckets) != 2 {
		t.Fatalf("周分桶数=%d want 2: %+v", len(wrep.Buckets), wrep.Buckets)
	}
	for _, b := range wrep.Buckets {
		if !containsW(b.Bucket) {
			t.Fatalf("周桶键形态不符: %q", b.Bucket)
		}
	}
	// 月桶：8 天前跨月（12-03 − 8d = 11-25）⇒ 2 桶
	mrep, err := ov.EfficiencyReport(context.Background(), 30, "month")
	if err != nil {
		t.Fatal(err)
	}
	if len(mrep.Buckets) != 2 {
		t.Fatalf("月分桶数=%d want 2: %+v", len(mrep.Buckets), mrep.Buckets)
	}
}

func containsW(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '-' && s[i+1] == 'W' {
			return true
		}
	}
	return false
}
