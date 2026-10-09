package scheduler_test

// 批次二百五十一 AskUserBySession 引擎挂起面单测：提问落审批行分族+事件发布+
// waiting_approval 挂起/回迁+答案回传；超窗结局=timeout（工具面转「按假设继续」指令）。

import (
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// waitAskRow 等待提问行出现（AskUserSubmit 在挂起前落库）。
func waitAskRow(t *testing.T, f fixture, sessionID string) *model.Approval {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var rows []model.Approval
		f.db.Where("session_id = ? AND request_type = ?", sessionID, model.RequestTypeAskUser).Find(&rows)
		if len(rows) > 0 {
			return &rows[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("提问行未在窗口内出现")
	return nil
}

func TestAskUserBySessionAnswered(t *testing.T) {
	f := newFixture(t, time.Minute)
	db := f.db
	sess := &model.Session{SessionID: "s-au-1", CaseID: "c-au-1", Status: "running", Host: "h1", Creator: "murph"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	type res struct {
		answer, outcome string
		err             error
	}
	done := make(chan res, 1)
	go func() {
		a, o, err := f.sched.AskUserBySession(t.Context(), "s-au-1", "目标是 A 还是 B？", "缺省按 A 处理", []string{"A 机", "B 机"})
		done <- res{a, o, err}
	}()

	row := waitAskRow(t, f, "s-au-1")
	if _, err := f.gate.Decide(t.Context(), row.ApprovalID, model.ApprovalApproved, "murph", "B 机", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.outcome != "answered" || r.answer != "B 机" {
			t.Fatalf("答案回传不符: %s %q", r.outcome, r.answer)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("挂起未在决策后收敛")
	}

	// 会话状态回迁 running；挂起事件按分族 request_type 上卡。
	fresh, err := repo.GetSession(t.Context(), db, "s-au-1")
	if err != nil || fresh.Status != model.SessionRunning {
		t.Fatalf("状态应回迁 running: %+v err=%v", fresh, err)
	}
	var evs []model.Event
	db.Where("session_id = ? AND type = ?", "s-au-1", "approval_requested").Find(&evs)
	if len(evs) == 0 {
		t.Fatal("应发布 approval_requested 事件")
	}
	if rt := eventPayloadField(t, evs[0].Payload, "request_type"); rt != model.RequestTypeAskUser {
		t.Fatalf("事件应按 ask_user 分族: %q payload=%s", rt, evs[0].Payload)
	}
}

func TestAskUserBySessionTimeout(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.gate.SetAskTimeout(120 * time.Millisecond)
	sess := &model.Session{SessionID: "s-au-2", CaseID: "c-au-2", Status: "running", Host: "h2", Creator: "murph"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	// 无人应答：窗口过后按 timeout 结局返回（工具面转「按声明假设继续」）。
	answer, outcome, err := f.sched.AskUserBySession(t.Context(), "s-au-2", "还继续吗？", "默认继续巡检", nil)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != "timeout" || answer != "" {
		t.Fatalf("超窗应 timeout 空答案: %s %q", outcome, answer)
	}
	fresh, _ := repo.GetSession(t.Context(), f.db, "s-au-2")
	if fresh.Status != model.SessionRunning {
		t.Fatalf("超窗后状态应回迁 running: %s", fresh.Status)
	}
}
