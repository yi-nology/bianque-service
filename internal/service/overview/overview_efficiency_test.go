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
	// 三个分桶断言同时成立需要一个「日号 ≤8 且非周一」的锚点：
	//   - today/yest 同 ISO 周 ⇒ 锚点不能是周一（否则 yest=周日落上一周，周桶多一）；
	//   - old=锚点-8 天落上一月 ⇒ 锚点日号 ≤8（否则月桶少一）。
	// 取本月 3 日，撞周一顺延一天。报表只有下界（since=now-30d），未来时刻的夹具
	// 仍会被统计；这样任何日期跑都稳定（原实现直接取 now，周一/月末必红）。
	baseDay := 3
	mondayProbe := time.Date(now.Year(), now.Month(), baseDay, 12, 0, 0, 0, time.Local)
	if mondayProbe.Weekday() == time.Monday {
		baseDay++
	}
	base := time.Date(now.Year(), now.Month(), baseDay, 12, 0, 0, 0, time.Local)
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

// 档位分布（issue #5「档位使用分布」评估项）：三套正交档位独立计数；
// 空串归一 default（不臆造 auto/confirm 映射）；计数降序、同数按字典序稳定。
func TestEfficiencyModeDistribution(t *testing.T) {
	ov, _, db := newOverviewFixture(t)
	at := time.Now().Add(-time.Hour)
	seed := func(id, conv, policy, thinking string) {
		t.Helper()
		if err := db.Create(&model.Session{
			SessionID: id, CaseID: "c-" + id, Status: model.SessionSucceeded,
			ConvMode: conv, PolicyMode: policy, Thinking: thinking,
			CreatedAt: at, UpdatedAt: at.Add(time.Minute),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed("m1", "auto", "confirm", "high")
	seed("m2", "auto", "confirm", "")
	seed("m3", "deep", "auto", "low")
	seed("m4", "", "", "")

	rep, err := ov.EfficiencyReport(context.Background(), 30, "day")
	if err != nil {
		t.Fatal(err)
	}
	counts := func(list []ModeCount) map[string]int {
		m := map[string]int{}
		for _, c := range list {
			m[c.Value] = c.Sessions
		}
		return m
	}
	conv := counts(rep.ConvModes)
	if conv["auto"] != 2 || conv["deep"] != 1 || conv["default"] != 1 {
		t.Fatalf("conv 分布不符: %+v", rep.ConvModes)
	}
	if len(rep.ConvModes) == 0 || rep.ConvModes[0].Value != "auto" {
		t.Fatalf("conv 应按计数降序（auto 2 居首）: %+v", rep.ConvModes)
	}
	policy := counts(rep.PolicyModes)
	if policy["confirm"] != 2 || policy["auto"] != 1 || policy["default"] != 1 {
		t.Fatalf("policy 分布不符: %+v", rep.PolicyModes)
	}
	thinking := counts(rep.Thinking)
	if thinking["default"] != 2 || thinking["high"] != 1 || thinking["low"] != 1 {
		t.Fatalf("thinking 分布不符: %+v", rep.Thinking)
	}
	if rep.Thinking[0].Value != "default" {
		t.Fatalf("thinking 应按计数降序（default 2 居首）: %+v", rep.Thinking)
	}
}
