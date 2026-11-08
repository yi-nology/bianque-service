// 入口准入台账数据访问（批次五百二十五，方案 §3.2）。
//
// 判据面三条，都是「不报错但事实错」的类型：
//
//	回填只改目标行（错的行被改 = 台账与会话串了，且看不出来）；
//	回填不改判定结论（复算/联表更新很容易顺带刷新 created_at/would_accept）；
//	分桶与计数出自台账本身，不按今天的规则重算。
package repo

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func admRow(scope, disposition, reason, cell string, accept bool, age time.Duration) *model.AdmissionLog {
	return &model.AdmissionLog{
		Source: "im", Scope: scope, Actor: "u1", Addressed: true, Allowlisted: true,
		Cell: cell, Disposition: disposition, WouldAccept: accept, ReasonCode: reason,
		PolicyVersion: "v1", CreatedAt: time.Now().Add(-age),
	}
}

// TestBackfillAdmissionSessionTouchesOnlyTargetRow 回填补齐连接点，且不碰别的行。
func TestBackfillAdmissionSessionTouchesOnlyTargetRow(t *testing.T) {
	db, ctx := repoFixture(t)
	first := admRow("im_group", "explicit", "addressed_explicit", "listed_addressed", true, time.Minute)
	second := admRow("im_group", "ignore", "unlisted_unaddressed", "unlisted_unaddressed", false, time.Minute)
	if err := RecordAdmission(ctx, db, first); err != nil {
		t.Fatalf("落第一行失败: %v", err)
	}
	if err := RecordAdmission(ctx, db, second); err != nil {
		t.Fatalf("落第二行失败: %v", err)
	}
	if first.ID == 0 || second.ID == 0 {
		t.Fatalf("落库后必须回填主键，got id1=%d id2=%d", first.ID, second.ID)
	}

	firstBefore, secondBefore := *first, *second
	if err := BackfillAdmissionSession(ctx, db, first.ID, "sess-1"); err != nil {
		t.Fatalf("回填失败: %v", err)
	}

	var got1, got2 model.AdmissionLog
	if err := db.First(&got1, first.ID).Error; err != nil {
		t.Fatalf("读回第一行失败: %v", err)
	}
	if err := db.First(&got2, second.ID).Error; err != nil {
		t.Fatalf("读回第二行失败: %v", err)
	}
	if got1.SessionID != "sess-1" {
		t.Fatalf("目标行 session_id 应被回填，got %q", got1.SessionID)
	}
	if got2.SessionID != "" {
		t.Fatalf("非目标行不得被改，got %q", got2.SessionID)
	}
	// 判定结论是**历史事实**：回填是补连接点，不是重新判一次。
	for _, c := range []struct {
		got  model.AdmissionLog
		want model.AdmissionLog
	}{{got1, firstBefore}, {got2, secondBefore}} {
		if c.got.Disposition != c.want.Disposition || c.got.Cell != c.want.Cell {
			t.Fatalf("回填不得改动处置档/格子，got %q/%q want %q/%q",
				c.got.Disposition, c.got.Cell, c.want.Disposition, c.want.Cell)
		}
		if c.got.WouldAccept != c.want.WouldAccept || c.got.ReasonCode != c.want.ReasonCode {
			t.Fatalf("回填不得改动判定结论，got %+v want %+v", c.got, c.want)
		}
		if !c.got.CreatedAt.Equal(c.want.CreatedAt) {
			t.Fatalf("回填不得改动判定时刻，got %v want %v", c.got.CreatedAt, c.want.CreatedAt)
		}
	}
}

// TestBackfillAdmissionSessionNoOpWithoutBothEnds 没有要连的两端时 no-op。
func TestBackfillAdmissionSessionNoOpWithoutBothEnds(t *testing.T) {
	db, ctx := repoFixture(t)
	row := admRow("im_group", "explicit", "addressed_explicit", "listed_addressed", true, time.Minute)
	if err := RecordAdmission(ctx, db, row); err != nil {
		t.Fatalf("落库失败: %v", err)
	}
	if err := BackfillAdmissionSession(ctx, db, 0, "sess-x"); err != nil {
		t.Fatalf("logID=0 应 no-op，got %v", err)
	}
	if err := BackfillAdmissionSession(ctx, db, row.ID, ""); err != nil {
		t.Fatalf("sessionID 空 应 no-op，got %v", err)
	}
	var got model.AdmissionLog
	if err := db.First(&got, row.ID).Error; err != nil {
		t.Fatalf("读回失败: %v", err)
	}
	if got.SessionID != "" {
		t.Fatalf("no-op 不得写入，got %q", got.SessionID)
	}
}

// TestAdmissionStatsReadLedgerNotRules 计数与分桶只读台账（含窗口外与旧规则行不动）。
func TestAdmissionStatsReadLedgerNotRules(t *testing.T) {
	db, ctx := repoFixture(t)
	mk := func(d, reason string, accept bool) {
		if err := RecordAdmission(ctx, db, admRow("im_group", string(d), reason, "listed_addressed", accept, time.Minute)); err != nil {
			t.Fatalf("落库失败: %v", err)
		}
	}
	mk("explicit", "addressed_explicit", true)
	mk("inferred", "listed_inferred", true)
	mk("ignore", "unlisted_unaddressed", false)
	// 窗口外的行：放一天多以前，计数与分桶都必须排除它。
	if err := RecordAdmission(ctx, db, admRow("im_group", "ignore", "unlisted_unaddressed", "unlisted_unaddressed", false, 25*time.Hour)); err != nil {
		t.Fatalf("落窗口外行失败: %v", err)
	}

	accept, total, err := AdmissionWouldAccept(ctx, db, time.Now().Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if total != 3 || accept != 2 {
		t.Fatalf("窗口内 total/accept 应为 3/2，got %d/%d", total, accept)
	}

	buckets, err := AdmissionBuckets(ctx, db, time.Now().Add(-24*time.Hour), 20)
	if err != nil {
		t.Fatalf("分桶失败: %v", err)
	}
	if len(buckets) != 3 {
		t.Fatalf("三桶（三个不同 disposition+reason）got %d: %+v", len(buckets), buckets)
	}
	var sum int64
	for _, b := range buckets {
		sum += b.Count
	}
	if sum != total {
		t.Fatalf("分桶求和 %d != 总数 %d（两者不同源就会对不上）", sum, total)
	}
	// limit 生效：拿到第 1 桶而不是全部。
	one, err := AdmissionBuckets(ctx, db, time.Now().Add(-24*time.Hour), 1)
	if err != nil {
		t.Fatalf("分桶失败: %v", err)
	}
	if len(one) != 1 {
		t.Fatalf("limit=1 应只回 1 桶，got %d", len(one))
	}
}

// TestRecordAdmissionNilSafe 台账面缺失不得 panic、不得阻断。
func TestRecordAdmissionNilSafe(t *testing.T) {
	ctx := context.Background()
	if err := RecordAdmission(ctx, nil, admRow("im_group", "explicit", "addressed_explicit", "listed_addressed", true, 0)); err != nil {
		t.Fatalf("nil db 应 no-op，got %v", err)
	}
	if err := RecordAdmission(ctx, nil, nil); err != nil {
		t.Fatalf("nil 行应 no-op，got %v", err)
	}
	if err := BackfillAdmissionSession(ctx, nil, 1, "s"); err != nil {
		t.Fatalf("nil db 回填应 no-op，got %v", err)
	}
	accept, total, err := AdmissionWouldAccept(ctx, nil, time.Now())
	if err != nil || accept != 0 || total != 0 {
		t.Fatalf("nil db 计数应为 0/0 且不报错，got %d/%d %v", accept, total, err)
	}
}
