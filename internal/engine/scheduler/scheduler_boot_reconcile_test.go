package scheduler_test

// 启动孤儿对账与轮次生命周期括号测试（批次二百八十四，sess-1010 发版重启卡死在案）：
//   - RecoverBootOrphans：进程启动即收割「本副本名下+running+最后事件早于进程启动锚点」
//     的孤儿（不等 recover_stall 事件静默），排队输入同步明示结算——消灭「会话卡 running+
//     后继输入排队死锁」窗口；
//   - 豁免面：boot 后仍有事件的会话（活编排）与他副本名下会话不误收；
//   - RecoverBootGrace 负=整体关闭；直构 &Scheduler{}（无锚点）不对账；
//   - turn_started/turn_ended 事件对：正常收尾恰一对且 closed_by=loop，启动对账关闭
//     开放括号时 closed_by=boot-reconcile。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// bootOrphan 直造「上一具进程尸体留下的」running 会话：最后事件早于进程启动锚点，
// 并带一条排队中（admitted）输入——复刻 sess-1010「发版重启杀在途轮次+后继输入排队」现场。
func bootOrphan(t *testing.T, f fixture, age time.Duration) *model.Session {
	t.Helper()
	now := time.Now()
	sess := &model.Session{
		SessionID: "sess-boot-" + randHex(4), CaseID: "boot-" + randHex(4),
		Entry: "incident", Host: "localhost", Status: model.SessionRunning,
		Title: "孤儿会话", CreatedAt: now.Add(-age),
	}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	ev := &model.Event{SessionID: sess.SessionID, CaseID: sess.CaseID,
		Type: "turn_started", Level: "info", Payload: json.RawMessage(`{}`), CreatedAt: now.Add(-age)}
	if err := f.db.Create(ev).Error; err != nil {
		t.Fatal(err)
	}
	q := &model.SessionInput{SessionID: sess.SessionID, Status: "admitted", Content: "排队补充", CreatedAt: now}
	if err := f.db.Create(q).Error; err != nil {
		t.Fatal(err)
	}
	return sess
}

func sessionStatus(t *testing.T, f fixture, sessionID string) string {
	t.Helper()
	var sess model.Session
	if err := f.db.Where("session_id = ?", sessionID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	return sess.Status
}

func eventPayload(t *testing.T, f fixture, sessionID, typ string) map[string]any {
	t.Helper()
	var ev model.Event
	if err := f.db.Where("session_id = ? AND type = ?", sessionID, typ).First(&ev).Error; err != nil {
		t.Fatalf("事件 %s 缺失 session=%s: %v", typ, sessionID, err)
	}
	var p map[string]any
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		t.Fatalf("事件 %s 载荷解析失败: %v", typ, err)
	}
	return p
}

// 主线：陈旧孤儿被启动对账收敛 failed+轮括号关闭+排队明示结算；活会话（boot 后有事件）
// 与他副本名下会话不误收。
func TestRecoverBootOrphansReclaimsStaleAndSparesLive(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	stale := bootOrphan(t, f, time.Hour)

	// 活会话：running 且 boot 后（现在）仍有事件——同标识存活进程推进中，免检。
	live := bootOrphan(t, f, time.Hour)
	f.db.Create(&model.Event{SessionID: live.SessionID, CaseID: live.CaseID,
		Type: "reasoning", Level: "info", Payload: json.RawMessage(`{}`), CreatedAt: time.Now()})

	// 他副本名下：归 RecoverInterrupted 心跳/静默判定管，启动对账不碰。
	other := bootOrphan(t, f, time.Hour)
	f.db.Model(&model.Session{}).Where("session_id = ?", other.SessionID).Update("owner", "other-host")

	if err := f.sched.RecoverBootOrphans(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := sessionStatus(t, f, stale.SessionID); got != model.SessionFailed {
		t.Errorf("陈旧孤儿应 failed，got %s", got)
	}
	var staleSess model.Session
	f.db.Where("session_id = ?", stale.SessionID).First(&staleSess)
	if !strings.Contains(staleSess.FinalReport, "启动对账回收") {
		t.Errorf("恢复说明应注明启动对账路径:\n%s", staleSess.FinalReport)
	}
	ended := eventPayload(t, f, stale.SessionID, "turn_ended")
	if ended["closed_by"] != "boot-reconcile" || ended["status"] != model.SessionFailed {
		t.Errorf("轮括号应由启动对账关闭: %v", ended)
	}
	var qi model.SessionInput
	if err := f.db.Where("session_id = ? AND status = 'admitted'", stale.SessionID).First(&qi).Error; err == nil {
		t.Errorf("排队输入应明示结算（discarded），仍 admitted: %s", qi.Content)
	}

	if got := sessionStatus(t, f, live.SessionID); got != model.SessionRunning {
		t.Errorf("活会话（boot 后有事件）不得误收，got %s", got)
	}
	if got := sessionStatus(t, f, other.SessionID); got != model.SessionRunning {
		t.Errorf("他副本名下会话不得误收，got %s", got)
	}
}

// RecoverBootGrace 负=整体关闭：回落常规恢复循环（事件静默路径），启动对账不动手。
func TestRecoverBootOrphansDisabledByNegativeGrace(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	stale := bootOrphan(t, f, time.Hour)

	s2 := scheduler.New(contract.Deps{DB: f.db, RecoverBootGrace: -time.Second})
	if err := s2.RecoverBootOrphans(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := sessionStatus(t, f, stale.SessionID); got != model.SessionRunning {
		t.Errorf("负宽限应关闭启动对账，会话被误收: %s", got)
	}
}

// 正常收尾的轮次括号：turn_started/turn_ended 各恰 1 条，ended 带 closed_by=loop 与
// 会话终态（停机路径不落 ended 的守卫见 scheduler.go 注释；e2e A105 段覆盖重启定性）。
func TestHandleTaskTurnLifecycleEvents(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	sess := newSession(t, f, "内存OOM")
	if status, err := f.sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("期望 succeeded, got %s err=%v", status, err)
	}
	if n := countEvents(t, f, "turn_started"); n != 1 {
		t.Errorf("turn_started 应恰 1 条，got %d", n)
	}
	if n := countEvents(t, f, "turn_ended"); n != 1 {
		t.Errorf("turn_ended 应恰 1 条，got %d", n)
	}
	ended := eventPayload(t, f, sess.SessionID, "turn_ended")
	if ended["status"] != "succeeded" || ended["closed_by"] != "loop" {
		t.Errorf("turn_ended 载荷不符: %v", ended)
	}
}

// panicAttachments 附件面注入 panic 的夹具（批次二百九十六）：ConsumeForRound 在
// 轮括号开启后（认领+turn_started 之后）执行——模拟用户代码面 panic 的收口路径。
type panicAttachments struct{}

func (panicAttachments) ConsumeForRound(_ context.Context, _ string) (string, error) {
	panic("attachment boom")
}

// panic 收口测试：括号开启后 panic → recoverPanic 关括号（closed_by=panic）——
// turn_ended 是带 opener 的正常闭合，不产生孤儿 closer（批 284 自留口子的收口）。
func TestPanicPathClosesTurnBracket(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	sess := newSession(t, f, "内存OOM")
	deps := f.sched.Deps()
	deps.Attachments = panicAttachments{}
	f.sched.Swap(deps)

	// panic 被 recoverPanic 就地收敛：HandleTask 正常返回（不把进程炸掉）。
	f.sched.HandleTask(context.Background(), sess)

	if got := sessionStatus(t, f, sess.SessionID); got != model.SessionFailed {
		t.Fatalf("panic 应就地收敛 failed，got %s", got)
	}
	if n := countEvents(t, f, "turn_started"); n != 1 {
		t.Fatalf("turn_started 应恰 1 条（括号已开），got %d", n)
	}
	if n := countEvents(t, f, "turn_ended"); n != 1 {
		t.Fatalf("turn_ended 应恰 1 条（panic 收口闭合），got %d", n)
	}
	ended := eventPayload(t, f, sess.SessionID, "turn_ended")
	if ended["closed_by"] != "panic" {
		t.Fatalf("closed_by 应为 panic: %v", ended)
	}
}
