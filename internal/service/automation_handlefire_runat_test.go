package service

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/ekit/data/timertask"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// run_at 规则 HandleFire 全链（定时任务回调路径）：到点建会话 → 补账 → 条件完结。
func TestHandleFireRunAtCompletes(t *testing.T) {
	f := newAutoFixture(t)
	ctx := context.Background()
	at := time.Now().Add(-1 * time.Second).Truncate(time.Second)
	a := &model.Automation{ID: "auto-onshot", Title: "一次性", Enabled: true, Status: "active",
		TriggerType: "run_at", OverlapPolicy: "skip", RunAt: &at, NextRunAt: &at}
	if err := f.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	f.svc.sessionCreator = func(_ context.Context, _, _, _, _, _, policyMode, creator string) (*model.Session, error) {
		return &model.Session{SessionID: "sess-onshot", Status: "created", PolicyMode: policyMode}, nil
	}
	f.svc.validateExpert = func(string) error { return nil }

	task := &timertask.Task{ID: taskID(a.ID, at.Unix()), Action: fireTaskAction,
		Param: a.ID, CreateTime: at.Unix(), EndTime: at.Unix()}
	if err := f.svc.HandleFire(ctx, task); err != nil {
		t.Fatalf("HandleFire 不应报错: %v", err)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" || got.NextRunAt != nil {
		t.Fatalf("一次性规则应完结: status=%s next=%v", got.Status, got.NextRunAt)
	}
	var run model.AutomationRun
	if err := f.db.First(&run, "automation_id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if run.SessionID != "sess-onshot" {
		t.Fatalf("run 行应绑定会话: %+v", run)
	}
}
