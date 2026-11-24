// 自动化健康面数据访问（批681）：健康游标写读一致 + 运行摘要窗口查询。
package repo

import (
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestUpdateAutomationHealth(t *testing.T) {
	db, ctx := repoFixture(t)
	a := seedAutomation(t, db, "auto-h1", true, "active", nil)
	if err := UpdateAutomationHealth(ctx, db, a.ID, 3, 3); err != nil {
		t.Fatalf("update health: %v", err)
	}
	var got model.Automation
	if err := db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.ConsecutiveFailures != 3 || got.HealthNotifiedStreak != 3 {
		t.Fatalf("health cursors = (%d,%d), want (3,3)", got.ConsecutiveFailures, got.HealthNotifiedStreak)
	}
	// 恢复清零。
	if err := UpdateAutomationHealth(ctx, db, a.ID, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.ConsecutiveFailures != 0 || got.HealthNotifiedStreak != 0 {
		t.Fatalf("恢复未清零: (%d,%d)", got.ConsecutiveFailures, got.HealthNotifiedStreak)
	}
}

func TestListAutomationRunDigests(t *testing.T) {
	db, ctx := repoFixture(t)
	a1 := seedAutomation(t, db, "auto-d1", true, "active", nil)
	a2 := seedAutomation(t, db, "auto-d2", true, "active", nil)
	now := time.Now().Unix()
	// a1: 7 条，只取最近 5，且 id DESC；a2: 1 条（负 fire_ts=手动拍占位）。
	for i := 0; i < 7; i++ {
		if _, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
			AutomationID: a1.ID, FireTS: now + int64(i), Status: model.AutomationRunCreated,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: a2.ID, FireTS: -now, Status: model.AutomationRunCreated,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := ListAutomationRunDigests(ctx, db, []string{a1.ID, a2.ID}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got[a1.ID]) != 5 {
		t.Fatalf("a1 digests = %d, want 5", len(got[a1.ID]))
	}
	if got[a1.ID][0].FireTS <= got[a1.ID][1].FireTS {
		t.Fatalf("digests not newest-first: %+v", got[a1.ID])
	}
	if len(got[a2.ID]) != 1 {
		t.Fatalf("a2 digests = %d, want 1", len(got[a2.ID]))
	}
	// 空 ids / 非正 limit：空结果不报错。
	empty, err := ListAutomationRunDigests(ctx, db, nil, 5)
	if err != nil || len(empty) != 0 {
		t.Fatalf("nil ids: got=%v err=%v", empty, err)
	}
}
