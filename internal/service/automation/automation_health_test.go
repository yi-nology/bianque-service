// 定时任务健康面单测（批681）：连败口径表驱动 + 扫描节流/恢复/熔断。
package automation

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestFailureStreak(t *testing.T) {
	run := func(status, outcome string) model.AutomationRun {
		return model.AutomationRun{Status: status, Outcome: outcome}
	}
	cases := []struct {
		name string
		rows []model.AutomationRun // id DESC：最新在前
		want int
	}{
		{"成功截断", []model.AutomationRun{
			run(model.AutomationRunCreated, model.AutomationRunOutcomeSucceeded),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}, 0},
		{"needs_review 截断", []model.AutomationRun{
			run(model.AutomationRunCreated, model.AutomationRunOutcomeNeedsReview),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}, 0},
		{"重跳过不算失败", []model.AutomationRun{
			run(model.AutomationRunSkippedOverlap, ""),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}, 2},
		{"pending 截断", []model.AutomationRun{
			run(model.AutomationRunPending, ""),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}, 0},
		{"enqueue 失败计入", []model.AutomationRun{
			run(model.AutomationRunFailedEnqueue, ""),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}, 3},
		{"不足阈值", []model.AutomationRun{
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}, 2},
	}
	for _, c := range cases {
		if got := failureStreak(c.rows); got != c.want {
			t.Errorf("%s: streak=%d want %d", c.name, got, c.want)
		}
	}
}

func TestNormalizeFailureThreshold(t *testing.T) {
	if got, err := normalizeFailureThreshold(0); err != nil || got != 3 {
		t.Fatalf("0 => (%d,%v), want (3,nil)", got, err)
	}
	if got, err := normalizeFailureThreshold(20); err != nil || got != 20 {
		t.Fatalf("20 => (%d,%v)", got, err)
	}
	if _, err := normalizeFailureThreshold(21); err == nil {
		t.Fatal("21 应 400")
	}
}

type healthCall struct {
	id         string
	streak     int
	autoPaused bool
}

func TestSweepHealthNotifyThrottleAndReset(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	var calls []healthCall
	f.svc.SetHealthHook(func(x *model.Automation, streak, _ int, autoPaused bool, _ string) error {
		calls = append(calls, healthCall{id: x.ID, streak: streak, autoPaused: autoPaused})
		return nil
	})
	// 三次失败 → 推一次。
	f.seedHealthRuns(t, a.ID, model.AutomationRunCreated, model.AutomationRunOutcomeFailed, 3)
	f.svc.SweepHealth(context.Background())
	if len(calls) != 1 || calls[0].streak != 3 {
		t.Fatalf("calls=%+v, want 1 次 streak=3", calls)
	}
	// 同连败数再扫：不重复推。
	f.svc.SweepHealth(context.Background())
	if len(calls) != 1 {
		t.Fatalf("重复扫描重复推送: %+v", calls)
	}
	// 第 6 次 → 再推一次。
	f.seedHealthRuns(t, a.ID, model.AutomationRunCreated, model.AutomationRunOutcomeFailed, 3)
	f.svc.SweepHealth(context.Background())
	if len(calls) != 2 || calls[1].streak != 6 {
		t.Fatalf("calls=%+v, want 第 2 次 streak=6", calls)
	}
	// 成功 → 清零且不推。
	f.seedHealthRuns(t, a.ID, model.AutomationRunCreated, model.AutomationRunOutcomeSucceeded, 1)
	f.svc.SweepHealth(context.Background())
	if len(calls) != 2 {
		t.Fatalf("恢复后仍推送: %+v", calls)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.ConsecutiveFailures != 0 || got.HealthNotifiedStreak != 0 {
		t.Fatalf("恢复未清零: (%d,%d)", got.ConsecutiveFailures, got.HealthNotifiedStreak)
	}
}

func TestSweepHealthAutoPause(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	if err := f.db.Model(&model.Automation{}).Where("id = ?", a.ID).
		Update("auto_pause_on_failure", true).Error; err != nil {
		t.Fatal(err)
	}
	var paused []healthCall
	f.svc.SetHealthHook(func(_ *model.Automation, streak, _ int, autoPaused bool, _ string) error {
		paused = append(paused, healthCall{streak: streak, autoPaused: autoPaused})
		return nil
	})
	f.seedHealthRuns(t, a.ID, model.AutomationRunCreated, model.AutomationRunOutcomeFailed, 3)
	f.svc.SweepHealth(context.Background())
	if len(paused) != 1 || !paused[0].autoPaused {
		t.Fatalf("未通知已自动暂停: %+v", paused)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != model.AutomationStatusFailed || got.Enabled || got.NextRunAt != nil || got.LastError == "" {
		t.Fatalf("熔断终态不对: %+v", got)
	}
	// 已 failed 不在 active 扫描面：再扫不重复推。
	f.svc.SweepHealth(context.Background())
	if len(paused) != 1 {
		t.Fatalf("熔断后重复推送: %+v", paused)
	}
}

// seedHealthRuns 追加 n 条已结论 run（fire_ts 随既有条数递推，避开 (id,fire_ts) 唯一约束）。
func (f *AutoFixture) seedHealthRuns(t *testing.T, id, status, outcome string, n int) {
	t.Helper()
	var cnt int64
	if err := f.db.Model(&model.AutomationRun{}).Where("automation_id = ?", id).Count(&cnt).Error; err != nil {
		t.Fatal(err)
	}
	base := time.Now().Unix() + cnt*10
	for i := 0; i < n; i++ {
		if _, err := repo.CreateAutomationRun(context.Background(), f.db, &model.AutomationRun{
			AutomationID: id, FireTS: base + int64(i), Status: status, Outcome: outcome,
		}); err != nil {
			t.Fatalf("seed run: %v", err)
		}
	}
}
