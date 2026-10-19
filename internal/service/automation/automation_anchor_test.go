package automation

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 锚点条件推进（CAS）：HandleFire 锚点校验与续约落库之间的 check-then-act 窗口
// （规则恰被改期）由此闭合——改期后仍在途的旧拍任务在谓词处死亡，不覆盖新锚点。
func TestAnchorConditionalAdvance(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	t1 := time.Now().Add(1 * time.Hour).Truncate(time.Second)
	t2 := t1.Add(24 * time.Hour)
	t9 := t1.Add(72 * time.Hour)
	a := &model.Automation{ID: "auto-cas", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *", OverlapPolicy: "parallel", NextRunAt: &t1}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}

	// 持有 t1 → 推进 t2 成功。
	ok, err := repo.AdvanceAutomationNext(ctx, f.db, a.ID, t1, t2)
	if err != nil || !ok {
		t.Fatalf("持有锚点应推进成功: ok=%v err=%v", ok, err)
	}
	// 旧锚点 t1 再推进 → false（本拍已消费，防重复续约）。
	if ok, _ := repo.AdvanceAutomationNext(ctx, f.db, a.ID, t1, t9); ok {
		t.Fatal("已消费的锚点不得再次推进")
	}
	// 改期到 t9 后，仍在途的 t2 拍漂移：推进被拒且 t9 不被覆盖。
	if err := repo.SetAutomationNext(ctx, f.db, a.ID, t9); err != nil {
		t.Fatal(err)
	}
	if ok, err := repo.AdvanceAutomationNext(ctx, f.db, a.ID, t2, t1); ok || err != nil {
		t.Fatalf("漂移拍不得推进: ok=%v err=%v", ok, err)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.NextRunAt == nil || got.NextRunAt.Unix() != t9.Unix() {
		t.Fatalf("改期锚点应保持不变: %v", got.NextRunAt)
	}
}

// scheduleNext 到点分支遇锚点漂移：cron 续约返回 ErrAnchorDrifted 且锚点保持新值。
func TestScheduleNextAnchorDrift(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	t1 := time.Now().Add(1 * time.Hour).Truncate(time.Second)
	t9 := t1.Add(72 * time.Hour)
	a := &model.Automation{ID: "auto-drift", Enabled: true, Status: "active",
		TriggerType: "cron", CronExpr: "0 9 * * *", OverlapPolicy: "parallel", NextRunAt: &t9}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	err := f.svc.scheduleNext(ctx, a, t1, true)
	if !errors.Is(err, ErrAnchorDrifted) {
		t.Fatalf("期望 ErrAnchorDrifted, got %v", err)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.NextRunAt == nil || got.NextRunAt.Unix() != t9.Unix() {
		t.Fatalf("漂移后锚点应保持改期值: %v", got.NextRunAt)
	}
}

// run_at 规则改期后旧拍完结被拒：规则保持 active（旧拍完结不得误杀新排期）。
func TestScheduleNextCompleteAnchorDrift(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	t1 := time.Now().Add(1 * time.Hour).Truncate(time.Second)
	t9 := t1.Add(72 * time.Hour)
	a := &model.Automation{ID: "auto-runat", Enabled: true, Status: "active",
		TriggerType: "run_at", OverlapPolicy: "parallel", RunAt: &t9, NextRunAt: &t9}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.svc.scheduleNext(ctx, a, t1, true); !errors.Is(err, ErrAnchorDrifted) {
		t.Fatalf("期望 ErrAnchorDrifted, got %v", err)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != "active" || got.NextRunAt == nil || got.NextRunAt.Unix() != t9.Unix() {
		t.Fatalf("改期后的 run_at 规则不得被旧拍完结: status=%s next=%v", got.Status, got.NextRunAt)
	}
}

// run_at 到点完结（happy path）：持有锚点 → 条件完结成功，锚点清空、status=completed。
func TestScheduleNextRunAtComplete(t *testing.T) {
	f := NewAutoFixture(t)
	ctx := context.Background()
	t1 := time.Now().Add(1 * time.Hour).Truncate(time.Second)
	a := &model.Automation{ID: "auto-runat-ok", Enabled: true, Status: "active",
		TriggerType: "run_at", OverlapPolicy: "parallel", RunAt: &t1, NextRunAt: &t1}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.svc.scheduleNext(ctx, a, t1, true); err != nil {
		t.Fatalf("持有锚点的 run_at 完结不应报错: %v", err)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" || got.NextRunAt != nil {
		t.Fatalf("应完结: status=%s next=%v", got.Status, got.NextRunAt)
	}
}
