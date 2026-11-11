package session

// 首屏快照装配（P2）：钉的是**一次给齐**与**跨会话隔离**，不是「能不能取到」。
//
//  1. Snapshot = session + steps + approvals + 事件游标，一次调用全给（首屏请求数
//     3~4 → 1）；steps/approvals 只能是本会话的；
//  2. last_event_id 是本会话最大事件 id（用全表最大会让前端订阅时跳过本会话事件）；
//  3. 会话不存在时返回**与 Get 同款**错误——前端 404 分支不变，快照不得自创错误形态。

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

func newSnapshotSvc(t *testing.T) (*SessionSvc, *gorm.DB) {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.CaseStep{}, &model.Approval{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil), db
}

// seedSnapEvent 落一条事件并返回（游标断言要 id）。
func seedSnapEvent(t *testing.T, ctx context.Context, db *gorm.DB, sessionID, typ string, at time.Time) *model.Event {
	t.Helper()
	e := &model.Event{SessionID: sessionID, Type: typ, Level: "info", Payload: repo.MustPayload(nil), CreatedAt: at}
	if err := repo.InsertEvent(ctx, db, e); err != nil {
		t.Fatalf("落事件: %v", err)
	}
	return e
}

// 判据 1+2：首屏事实一次给齐且只含本会话。
func TestSnapshotBundlesFirstScreenFacts(t *testing.T) {
	svc, db := newSnapshotSvc(t)
	ctx := context.Background()
	sess, err := svc.Create(ctx, "incident", "首屏快照", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	other, err := svc.Create(ctx, "incident", "他会话", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建他会话: %v", err)
	}

	for _, s := range []struct{ sess, stepType string }{{sess.SessionID, "plan"}, {other.SessionID, "execute"}} {
		if err := repo.CreateStep(ctx, db, &model.CaseStep{
			CaseID: "case-" + s.sess, SessionID: s.sess, Seq: 1, StepType: s.stepType, Status: "succeeded",
		}); err != nil {
			t.Fatalf("落环节: %v", err)
		}
	}
	exp := time.Now().Add(time.Hour)
	for _, id := range []string{"ap-own"} {
		if err := repo.CreateApproval(ctx, db, &model.Approval{
			ApprovalID: id, SessionID: sess.SessionID, CaseID: "case-own", PlanHash: "plan-" + id,
			RequestType: "kill", Status: model.ApprovalPending, CreatedBy: "alice", ExpiresAt: exp,
		}); err != nil {
			t.Fatalf("落审批: %v", err)
		}
	}
	if err := repo.CreateApproval(ctx, db, &model.Approval{
		ApprovalID: "ap-other", SessionID: other.SessionID, CaseID: "case-other", PlanHash: "plan-other",
		RequestType: "kill", Status: model.ApprovalPending, CreatedBy: "alice", ExpiresAt: exp,
	}); err != nil {
		t.Fatalf("落他会话审批: %v", err)
	}

	base := time.Now()
	seedSnapEvent(t, ctx, db, sess.SessionID, "step_started", base)
	ownLast := seedSnapEvent(t, ctx, db, sess.SessionID, "step_finished", base.Add(time.Second))
	otherLast := seedSnapEvent(t, ctx, db, other.SessionID, "step_finished", base.Add(2*time.Second))

	snap, err := svc.Snapshot(ctx, sess.SessionID)
	if err != nil {
		t.Fatalf("取快照: %v", err)
	}
	if snap.Session.SessionID != sess.SessionID {
		t.Fatalf("会话装配错: %s", snap.Session.SessionID)
	}
	// 注意：ListStepsBySession 的 Select 列表不含 session_id（契约就是不回该列），
	// 所以隔离靠**条数与内容**判定——他会话那条是 execute，混进来就会是 2 条。
	if len(snap.Steps) != 1 || snap.Steps[0].StepType != "plan" {
		t.Fatalf("环节应只含本会话 1 条 plan: %+v", snap.Steps)
	}
	if len(snap.Approvals) != 1 || snap.Approvals[0].ApprovalID != "ap-own" {
		t.Fatalf("审批应只含本会话: %+v", snap.Approvals)
	}
	if snap.LastEventID != ownLast.ID {
		t.Fatalf("游标应为本会话最大事件 id: got=%d want=%d", snap.LastEventID, ownLast.ID)
	}
	if snap.LastEventID >= otherLast.ID {
		t.Fatalf("游标混入了他会话进度: got=%d other=%d", snap.LastEventID, otherLast.ID)
	}
}

// 判据 3：不存在的会话 ⇒ 与 Get 同款错误（前端 404 分支不变）。
func TestSnapshotMissingSessionMatchesGetError(t *testing.T) {
	svc, _ := newSnapshotSvc(t)
	ctx := context.Background()
	_, _, getErr := svc.Get(ctx, "s-absent")
	if getErr == nil {
		t.Fatal("Get 对不存在的会话应报错（夹具前提不成立）")
	}
	_, snapErr := svc.Snapshot(ctx, "s-absent")
	if snapErr == nil {
		t.Fatal("快照对不存在的会话应报错")
	}
	if snapErr.Error() != getErr.Error() {
		t.Fatalf("快照应复用 Get 的错误形态:\n got=%q\nwant=%q", snapErr.Error(), getErr.Error())
	}
}
