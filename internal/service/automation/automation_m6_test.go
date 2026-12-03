// M6 定时任务强化判定：trace 贯穿（run→会话）/ 200 条轮转接线 / 接管认领孤儿会话
// （「建会话成功、回写 created 前崩溃」窗口不双建）。
package automation

import (
	"context"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/oekit/timertask"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// persistSession 把会话真落库（NewAutoFixture 的默认缝只返回内存对象，trace 回写无从验证）。
func (f *AutoFixture) persistSession(t *testing.T) {
	t.Helper()
	f.svc.sessionCreator = func(ctx context.Context, entry, _, _, _, _, _, creator string) (*model.Session, error) {
		sess := &model.Session{
			SessionID: "sess-m6", CaseID: "case-m6", Status: "created",
			Creator: creator, Entry: entry,
		}
		if err := f.db.WithContext(ctx).Create(sess).Error; err != nil {
			return nil, err
		}
		return sess, nil
	}
}

// 判据 1：到点拍生成 32 位 hex trace，落 run 行并同值回写会话；200 条窗口随拍剪枝。
func TestHandleFireTraceAndRetention(t *testing.T) {
	f := NewAutoFixture(t)
	f.persistSession(t)
	a := f.create(t, autoSpec())

	// 预置 205 条旧拍历史（给剪枝接线一个可观测的基数）
	for i := 0; i < 205; i++ {
		if err := f.db.Create(&model.AutomationRun{
			AutomationID: a.ID, FireTS: int64(1700000000 + i), Status: model.AutomationRunCreated,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := f.fireDue(t, a); err != nil {
		t.Fatalf("fire: %v", err)
	}

	runs, err := repo.ListAutomationRuns(context.Background(), f.db, a.ID, 200, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 200 {
		t.Fatalf("剪枝后应保留 200 条（200 口径接线），实际 %d", len(runs))
	}
	var created *model.AutomationRun
	for i := range runs {
		if runs[i].Status == model.AutomationRunCreated && runs[i].SessionID == "sess-m6" {
			created = &runs[i]
			break
		}
	}
	if created == nil {
		t.Fatalf("未找到本拍 created 行: %+v", runs[0])
	}
	if len(created.TraceID) != 32 {
		t.Fatalf("trace 应为 32 位 hex，实际 %q", created.TraceID)
	}
	if _, err := hex.DecodeString(created.TraceID); err != nil {
		t.Fatalf("trace 非 hex: %q", created.TraceID)
	}

	var sess model.Session
	if err := f.db.Where("session_id = ?", "sess-m6").First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.TraceID != created.TraceID {
		t.Fatalf("会话 trace 应与 run 同值：run=%q session=%q", created.TraceID, sess.TraceID)
	}
}

// 判据 2：run_pending 超窗接管时，若发现本拍孤儿会话（creator=automation:<id> 且
// created_at≥run.CreatedAt），认领并补账——不得再建第二条会话。
func TestTakeoverAdoptsOrphanSessionInsteadOfDoubleFire(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	fresh, err := repo.GetAutomation(context.Background(), f.db, a.ID)
	if err != nil || fresh.NextRunAt == nil {
		t.Fatalf("规则未排期: %v", err)
	}
	fireTS := fresh.NextRunAt.Unix()

	// winner 残留：pending 行超窗 + 已建会话（同 creator，建立时间晚于 run 行）
	old := time.Now().Add(-30 * time.Second)
	run := &model.AutomationRun{
		AutomationID: a.ID, FireTS: fireTS, Status: model.AutomationRunPending,
		TraceID: strings.Repeat("a", 32),
	}
	if err := f.db.Create(run).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(run).Update("created_at", old).Error; err != nil {
		t.Fatal(err)
	}
	orphan := &model.Session{
		SessionID: "sess-orphan", CaseID: "case-orphan", Status: "created",
		Creator: model.CreatorAutomation + a.ID,
	}
	if err := f.db.Create(orphan).Error; err != nil {
		t.Fatal(err)
	}

	if err := f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID(a.ID, fireTS), EndTime: fireTS, Action: fireTaskAction, Param: a.ID,
	}); err != nil {
		t.Fatalf("handle fire: %v", err)
	}
	if len(f.fired) != 0 {
		t.Fatalf("接管认领命中时不得再建会话（双建），实际新建 %d 条", len(f.fired))
	}

	got, err := repo.GetAutomationRun(context.Background(), f.db, a.ID, fireTS)
	if err != nil || got == nil {
		t.Fatalf("回读 run: %v", err)
	}
	if got.Status != model.AutomationRunCreated {
		t.Fatalf("接管后 run 应回填 created，实际 %s", got.Status)
	}
	if got.SessionID != "sess-orphan" {
		t.Fatalf("接管应认领孤儿会话，实际 %q", got.SessionID)
	}
	var sess model.Session
	if err := f.db.Where("session_id = ?", "sess-orphan").First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.TraceID != run.TraceID {
		t.Fatalf("认领时 trace 应回写孤儿会话：run=%q session=%q", run.TraceID, sess.TraceID)
	}
	// 补账：run_count / last_session_id 不得因 winner 崩溃而缺账
	fresh, _ = repo.GetAutomation(context.Background(), f.db, a.ID)
	if fresh.LastSessionID != "sess-orphan" {
		t.Fatalf("接管应补 last_session_id，实际 %q", fresh.LastSessionID)
	}
}

// 判据 3：手动触发（TriggerNow）同样生成 trace 并回写会话。
func TestTriggerNowCarriesTrace(t *testing.T) {
	f := NewAutoFixture(t)
	f.persistSession(t)
	a := f.create(t, autoSpec())

	sess, err := f.svc.TriggerNow(context.Background(), a.ID, adminViewerOf())
	if err != nil {
		t.Fatalf("trigger: %v", err)
	}
	if len(sess.TraceID) != 32 {
		t.Fatalf("返回会话应携带 trace，实际 %q", sess.TraceID)
	}
	runs, err := repo.ListAutomationRuns(context.Background(), f.db, a.ID, 10, 0)
	if err != nil || len(runs) == 0 {
		t.Fatalf("run 历史: %v len=%d", err, len(runs))
	}
	if runs[0].TraceID != sess.TraceID {
		t.Fatalf("手动拍 run/会话 trace 不一致：run=%q session=%q", runs[0].TraceID, sess.TraceID)
	}
}
