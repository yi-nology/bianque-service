package automation

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestExecOverview 近 7 天 vs 上一窗口聚合：created+outcome 归类、skipped 不入成功率分母、
// failed_enqueue 计失败、窗口外（>2N 天）不计、daily 补零到 7 点。
func TestExecOverview(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	now := time.Now()
	seed := func(status, outcome string, at time.Time) {
		t.Helper()
		if err := f.db.Create(&model.AutomationRun{
			AutomationID: a.ID, FireTS: at.Unix(), Status: status, Outcome: outcome, CreatedAt: at,
		}).Error; err != nil {
			t.Fatalf("seed run: %v", err)
		}
	}
	seed(model.AutomationRunCreated, model.SessionSucceeded, now.Add(-1*time.Hour))
	seed(model.AutomationRunCreated, model.SessionFailed, now.Add(-2*time.Hour))
	seed(model.AutomationRunSkippedOverlap, "", now.Add(-3*time.Hour))
	seed(model.AutomationRunFailedEnqueue, "", now.Add(-24*time.Hour))
	seed(model.AutomationRunCreated, model.SessionSucceeded, now.AddDate(0, 0, -8))
	seed(model.AutomationRunCreated, model.SessionSucceeded, now.AddDate(0, 0, -20))

	ov, err := f.svc.ExecOverview(context.Background(), 7, adminViewerOf())
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if ov.Days != 7 || len(ov.Daily) != 7 {
		t.Fatalf("days/daily = %d/%d", ov.Days, len(ov.Daily))
	}
	if ov.Total != 4 || ov.Succeeded != 1 || ov.Failed != 2 || ov.Skipped != 1 {
		t.Fatalf("current counts: %+v", ov)
	}
	if ov.SuccessRate != 1.0/3.0 {
		t.Fatalf("success rate = %v", ov.SuccessRate)
	}
	if ov.PrevTotal != 1 || ov.PrevSuccessRate != 1 {
		t.Fatalf("prev = %d/%v", ov.PrevTotal, ov.PrevSuccessRate)
	}
}
