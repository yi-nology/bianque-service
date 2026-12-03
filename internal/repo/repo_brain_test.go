// bq_brain_baseline + 事件直方图数据访问语义（批次二百二十三）：upsert 幂等、桶
// 裁剪保留最近 20、升序读取、逐会话/全局直方图分组计数。
package repo

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newBrainTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.BrainBaseline{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func TestBrainBaselineUpsertIdempotent(t *testing.T) {
	db := newBrainTestDB(t)
	ctx := context.Background()
	dist := []int64{1, 2, 3, 0, 0, 0, 0, 10, 4}
	if _, err := UpsertBrainBaseline(ctx, db, "k8s-diag", "s1", dist); err != nil {
		t.Fatalf("首存失败: %v", err)
	}
	if _, err := UpsertBrainBaseline(ctx, db, "k8s-diag", "s1", []int64{9, 9, 9, 9, 9, 9, 9, 9, 9}); err != nil {
		t.Fatalf("同会话重存失败: %v", err)
	}
	rows, err := ListBrainBaselines(ctx, db, "k8s-diag")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("同 (target,session) 应 upsert 幂等为一行: got %d 行", len(rows))
	}
	if rows[0].Dist != "[9,9,9,9,9,9,9,9,9]" {
		t.Fatalf("新值应覆盖旧值: %s", rows[0].Dist)
	}
}

func TestBrainBaselineCapPrunesOldest(t *testing.T) {
	db := newBrainTestDB(t)
	ctx := context.Background()
	// 灌 Cap+5 个会话（updated_at 由 GORM 自动维护，逐条写入时间单调）
	for i := 0; i < BrainBaselineCap+5; i++ {
		if _, err := UpsertBrainBaseline(ctx, db, "host-ops", "s"+string(rune('a'+i)), []int64{int64(i)}); err != nil {
			t.Fatalf("写入 %d 失败: %v", i, err)
		}
		time.Sleep(2 * time.Millisecond) // sqlite updated_at 秒级精度兜底：错开时间戳
	}
	rows, err := ListBrainBaselines(ctx, db, "host-ops")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(rows) != BrainBaselineCap {
		t.Fatalf("桶应裁剪到 %d 条: got %d", BrainBaselineCap, len(rows))
	}
	// 保留的应是最新的 Cap 条（sa..se 五条被淘汰；最小留下的=sf）
	if rows[0].SessionID != "sf" {
		t.Fatalf("最旧样本应被淘汰（首行应=sf）: got %s", rows[0].SessionID)
	}
}

func TestBrainBaselineBucketIsolation(t *testing.T) {
	db := newBrainTestDB(t)
	ctx := context.Background()
	_, _ = UpsertBrainBaseline(ctx, db, "k8s-diag", "s1", []int64{1})
	_, _ = UpsertBrainBaseline(ctx, db, "host-ops", "s1", []int64{2}) // 同 sid 不同桶=不同行
	rows, _ := ListBrainBaselines(ctx, db, "k8s-diag")
	if len(rows) != 1 || rows[0].Dist != "[1]" {
		t.Fatalf("桶应按 target 隔离: %+v", rows)
	}
}

func TestEventHistogramForSessions(t *testing.T) {
	db := newBrainTestDB(t)
	ctx := context.Background()
	evs := []model.Event{
		{SessionID: "s1", Type: "tool_call", Level: "info", CreatedAt: time.Now()},
		{SessionID: "s1", Type: "tool_result", Level: "info", CreatedAt: time.Now()},
		{SessionID: "s1", Type: "tool_call", Level: "info", CreatedAt: time.Now()},
		{SessionID: "s2", Type: "intent_routed", Level: "info", CreatedAt: time.Now()},
	}
	if err := db.Create(&evs).Error; err != nil {
		t.Fatalf("造数失败: %v", err)
	}
	hist, err := EventHistogramForSessions(ctx, db, []string{"s1", "s2", "s3"})
	if err != nil {
		t.Fatalf("直方图失败: %v", err)
	}
	if len(hist["s1"]) != 2 {
		t.Fatalf("s1 应两组: %+v", hist["s1"])
	}
	for _, r := range hist["s1"] {
		want := map[string]int64{"tool_call": 2, "tool_result": 1}
		if r.Count != want[r.Type] {
			t.Fatalf("s1 %s 计数应=%d: got %d", r.Type, want[r.Type], r.Count)
		}
	}
	if len(hist["s3"]) != 0 {
		t.Fatalf("无事件会话应无行: %+v", hist["s3"])
	}
	if out, err := EventHistogramForSessions(ctx, db, nil); err != nil || len(out) != 0 {
		t.Fatalf("空 ids 应空图非报错: %v %v", out, err)
	}
}

func TestEventHistogramSince(t *testing.T) {
	db := newBrainTestDB(t)
	ctx := context.Background()
	now := time.Now()
	evs := []model.Event{
		{SessionID: "s1", Type: "tool_call", CreatedAt: now},
		{SessionID: "s2", Type: "tool_call", CreatedAt: now},
		{SessionID: "s3", Type: "intent_routed", CreatedAt: now.Add(-48 * time.Hour)}, // 窗外
	}
	if err := db.Create(&evs).Error; err != nil {
		t.Fatalf("造数失败: %v", err)
	}
	rows, err := EventHistogramSince(ctx, db, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("直方图失败: %v", err)
	}
	counts := map[string]int64{}
	for _, r := range rows {
		counts[r.Type] = r.Count
	}
	if counts["tool_call"] != 2 {
		t.Fatalf("窗内 tool_call 应=2: %+v", counts)
	}
	if _, in := counts["intent_routed"]; in {
		t.Fatalf("窗外事件不应计入: %+v", counts)
	}
}
