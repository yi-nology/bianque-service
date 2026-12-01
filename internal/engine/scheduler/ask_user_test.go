package scheduler_test

// 批次二百五十一 AskUserBySession 引擎挂起面单测：提问落审批行分族+事件发布+
// waiting_approval 挂起/回迁+答案回传；超窗结局=timeout（工具面转「按假设继续」指令）。

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	ekitmetrics "github.com/oekit/metrics"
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
	if _, err := f.gate.Decide(t.Context(), row.ApprovalID, model.ApprovalApproved, "murph", "B 机", "", nil); err != nil {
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

// 批次五百四十四：挂起期的会话状态迁移写失败**不许静默**。
//
// 缺口形态：进入等待审批态的迁移写此前丢弃返回值——「写不进去」（DB 故障）与
// 「他方已处理」（零行竞态）都无声，会话状态可能与事实不符而面板上什么都看不到。
// 本用例钉的是**决策点**：写失败必须落进可观测面（迁移写失败计数），且**不阻断本轮**
// （提问单已提交，答复仍会回来）。
func TestAskUserSessionStatusWriteFailureIsVisible(t *testing.T) {
	f := newFixture(t, time.Minute)
	db := f.db
	sess := &model.Session{SessionID: "s-au-3", CaseID: "c-au-3", Status: "running", Host: "h3", Creator: "murph"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	// 只让「进入等待审批态」这一笔状态写失败（别的写点照常）。
	injectWaitingStatusFault(t, db, "fault-enter-waiting")
	before := sessionStatusWriteFailures(t, "running", "waiting_approval")

	type res struct {
		answer, outcome string
		err             error
	}
	done := make(chan res, 1)
	go func() {
		a, o, err := f.sched.AskUserBySession(t.Context(), "s-au-3", "继续吗？", "默认继续", []string{"继续", "停"})
		done <- res{a, o, err}
	}()
	row := waitAskRow(t, f, "s-au-3")
	if _, err := f.gate.Decide(t.Context(), row.ApprovalID, model.ApprovalApproved, "murph", "继续", "", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("迁移写失败不应阻断本轮（提问单已提交、答复已到）: %v", r.err)
		}
		if r.outcome != "answered" || r.answer != "继续" {
			t.Fatalf("答案回传不符: %s %q", r.outcome, r.answer)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("挂起未在决策后收敛")
	}

	after := sessionStatusWriteFailures(t, "running", "waiting_approval")
	if after != before+1 {
		t.Fatalf("迁移写失败必须落进可观测面（计数自增 1）: before=%v after=%v —— "+
			"丢弃返回值会让「写不进去」与「他方已处理」无声不可分辨", before, after)
	}
}

// injectWaitingStatusFault 只让「置为 waiting_approval」这一笔会话状态写失败。
func injectWaitingStatusFault(t *testing.T, db *gorm.DB, name string) {
	t.Helper()
	if err := db.Callback().Update().Before("gorm:update").Register(name, func(d *gorm.DB) {
		if d.Statement == nil || d.Statement.Table != "bq_session" {
			return
		}
		m, ok := d.Statement.Dest.(map[string]any)
		if !ok {
			return
		}
		if s, _ := m["status"].(string); s != model.SessionWaitingApproval {
			return
		}
		d.AddError(errors.New("注入的写故障: database is locked"))
	}); err != nil {
		t.Fatal(err)
	}
}

// sessionStatusWriteFailures 读迁移写失败计数的当前值（from→to 维度）。
func sessionStatusWriteFailures(t *testing.T, from, to string) float64 {
	t.Helper()
	fams, err := ekitmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, f := range fams {
		if f.GetName() != "bianque_session_status_write_failures_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			got := map[string]string{}
			for _, l := range m.GetLabel() {
				got[l.GetName()] = l.GetValue()
			}
			if got["from"] == from && got["to"] == to {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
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
