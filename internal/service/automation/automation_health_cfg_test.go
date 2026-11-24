// 失败处理配置面与调度预览（批681）：阈值归一/部分提交语义/schedule_rule 预览。
package automation

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestCreateFailureThresholdDefaultsAndBounds(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	if a.FailureThreshold != 3 || a.AutoPauseOnFailure {
		t.Fatalf("缺省应为 (3,false): %+v", a)
	}
	spec := autoSpec()
	spec.FailureThreshold = 5
	got := f.create(t, spec)
	if got.FailureThreshold != 5 {
		t.Fatalf("显式阈值未生效: %d", got.FailureThreshold)
	}
	bad := autoSpec()
	bad.FailureThreshold = 21
	if _, err := f.svc.Create(context.Background(), bad, adminViewerOf()); err == nil {
		t.Fatal("21 应 400")
	}
}

func TestUpdateFailurePolicyPartialSemantics(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	// 未携带开关/阈值：不改。
	if _, err := f.svc.Update(context.Background(), a.ID, &model.Automation{Title: "改名"}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	rows, err := f.svc.List(context.Background(), adminViewerOf())
	if err != nil || len(rows) != 1 {
		t.Fatalf("list: rows=%d err=%v", len(rows), err)
	}
	if rows[0].AutoPauseOnFailure || rows[0].FailureThreshold != 3 {
		t.Fatalf("普通编辑不应改失败策略: %+v", rows[0])
	}
	// 显式携带 false→true。
	if _, err := f.svc.Update(context.Background(), a.ID, &model.Automation{
		AutoPauseOnFailure: true, AutoPauseSet: true, FailureThreshold: 5,
	}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	rows, _ = f.svc.List(context.Background(), adminViewerOf())
	if !rows[0].AutoPauseOnFailure || rows[0].FailureThreshold != 5 {
		t.Fatalf("显式覆盖未生效: %+v", rows[0])
	}
	// 显式关回 false。
	if _, err := f.svc.Update(context.Background(), a.ID, &model.Automation{
		AutoPauseOnFailure: false, AutoPauseSet: true,
	}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	rows, _ = f.svc.List(context.Background(), adminViewerOf())
	if rows[0].AutoPauseOnFailure {
		t.Fatalf("显式关闭未生效: %+v", rows[0])
	}
}

func TestPreviewSchedule(t *testing.T) {
	f := NewAutoFixture(t)
	raw := `{"unit":"daily","interval":1,"hour":9,"minute":0}`
	times, err := f.svc.PreviewSchedule(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(times) != 5 {
		t.Fatalf("times=%d want 5", len(times))
	}
	for _, s := range times {
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			t.Fatalf("非 RFC3339: %s", s)
		}
	}
	if _, err := f.svc.PreviewSchedule(`{"unit":"bogus"}`); err == nil {
		t.Fatal("非法规则应报错")
	}
}
