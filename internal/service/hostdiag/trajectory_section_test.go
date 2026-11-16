package hostdiag

// 诊断包「执行轨迹」分节（批次五百八十六，kernel trajectory 收编）。
//
// 口径钉在用例里：
//   - 工具调用与结果按 call_id 配对 ⇒ 行收口(closed)+paired，时长是**实测差**（3s）；
//   - 只有调用没有结果 ⇒ 行停在 missing_result，并出现在 issues 里（不许静默丢）；
//   - 未配对的调用**没有** duration_ms 键（Duration 的 ok=false 一律省略——不拿 0
//     冒充瞬时完成，这是 kernel 的结构性纪律）；
//   - 分节取最近更新的会话，字段与行数如实。

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func TestTrajectorySection(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	base := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	if err := db.Create(&model.Session{
		SessionID: "s-traj", CaseID: "c-traj", Status: model.SessionRunning,
		CreatedAt: base, UpdatedAt: base.Add(time.Hour),
	}).Error; err != nil {
		t.Fatal(err)
	}

	step := uint64(7)
	evs := []model.Event{
		{SessionID: "s-traj", Type: "turn_started", Level: "info", CreatedAt: base},
		{SessionID: "s-traj", Type: "step_started", Level: "info", StepID: &step, CreatedAt: base.Add(1 * time.Second)},
		{SessionID: "s-traj", Type: "tool_call", Level: "info", StepID: &step,
			Payload: repo.MustPayload(map[string]any{"tool": "echo", "call_id": "c-1"}), CreatedAt: base.Add(2 * time.Second)},
		{SessionID: "s-traj", Type: "tool_result", Level: "info", StepID: &step,
			Payload: repo.MustPayload(map[string]any{"call_id": "c-1"}), CreatedAt: base.Add(5 * time.Second)},
		// 只调不回：Finalize 后是 missing_result（缺口必须显形，不许静默丢）。
		{SessionID: "s-traj", Type: "tool_call", Level: "info", StepID: &step,
			Payload: repo.MustPayload(map[string]any{"tool": "slow", "call_id": "c-2"}), CreatedAt: base.Add(6 * time.Second)},
		{SessionID: "s-traj", Type: "step_finished", Level: "info", StepID: &step, CreatedAt: base.Add(9 * time.Second)},
		{SessionID: "s-traj", Type: "turn_ended", Level: "info", CreatedAt: base.Add(10 * time.Second)},
	}
	if err := db.Create(&evs).Error; err != nil {
		t.Fatal(err)
	}

	diag := NewDiagSvc(db, "test-ver")
	raw, err := diag.trajectorySection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sec, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("分节应为 map，实际 %T", raw)
	}
	if got := sec["session_id"]; got != "s-traj" {
		t.Fatalf("应取最近更新的会话，实际 %v", got)
	}
	if got := sec["events"].(int); got != len(evs) {
		t.Fatalf("事件数应为 %d，实际 %d", len(evs), got)
	}

	timeline, ok := sec["timeline"].([]map[string]any)
	if !ok || len(timeline) == 0 {
		t.Fatalf("timeline 应为非空切片，实际 %T", sec["timeline"])
	}

	findTool := func(callID string) map[string]any {
		for _, r := range timeline {
			if r["kind"] == "tool_call" && strings.Contains(r["id"].(string), callID) {
				return r
			}
		}
		return nil
	}

	// ① 配对的工具行：closed + paired + 实测时长 3s。
	c1 := findTool("c-1")
	if c1 == nil {
		t.Fatalf("缺 c-1 的工具行：%v", timeline)
	}
	if c1["status"] != "closed" || c1["pairing"] != "paired" {
		t.Fatalf("c-1 应 closed+paired，实际 %v", c1)
	}
	if dur, ok := c1["duration_ms"]; !ok || dur != int64(3000) {
		t.Fatalf("c-1 时长应为实测 3000ms，实际 %v", c1["duration_ms"])
	}

	// ② 未配对的调用：missing_result，且**没有** duration_ms 键（不拿 0 冒充）。
	c2 := findTool("c-2")
	if c2 == nil {
		t.Fatalf("缺 c-2 的工具行：%v", timeline)
	}
	if c2["pairing"] != "missing_result" {
		t.Fatalf("c-2 应为 missing_result，实际 %v", c2)
	}
	if _, has := c2["duration_ms"]; has {
		t.Fatalf("未收口的行不得有 duration_ms（不拿 0 冒充实测）：%v", c2)
	}

	// ③ 缺口进 issues（可观测面的第二半）。
	issues, ok := sec["issues"].([]map[string]any)
	if !ok {
		t.Fatalf("issues 应为切片，实际 %T", sec["issues"])
	}
	found := false
	for _, it := range issues {
		if it["pairing"] == "missing_result" && it["call_id"] == "c-2" {
			found = true
		}
	}
	if !found {
		t.Fatalf("issues 应报出 c-2 的 missing_result，实际 %v", issues)
	}
}
