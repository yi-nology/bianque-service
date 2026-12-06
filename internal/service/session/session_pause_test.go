package session

// 运行暂停/继续服务面单测（#28）：仅工作流（entry=chain）放行；条件迁移
// running↔paused；非目标状态一律 stale（不静默成功）。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func pauseTestDB(t *testing.T) (*SessionSvc, *gorm.DB, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}, &model.SessionInput{}); err != nil {
		t.Fatal(err)
	}
	return NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil), db, context.Background()
}

func TestPauseResumeWorkflow(t *testing.T) {
	svc, db, ctx := pauseTestDB(t)
	if err := repo.CreateSession(ctx, db, &model.Session{
		SessionID: "s1", CaseID: "c1", Entry: "chain", Status: model.SessionRunning,
	}); err != nil {
		t.Fatal(err)
	}

	got, err := svc.Pause(ctx, "s1")
	if err != nil {
		t.Fatalf("运行中工作流应可暂停: %v", err)
	}
	if got.Status != model.SessionPaused {
		t.Fatalf("暂停后状态应为 paused，实得 %s", got.Status)
	}
	// 幂等：再暂停一次不报错。
	if again, err := svc.Pause(ctx, "s1"); err != nil || again.Status != model.SessionPaused {
		t.Fatalf("重复暂停应幂等, status=%v err=%v", again, err)
	}

	// 暂停期间可补充上下文：入队而不拒（恢复后由轮末队列消费），#28 体验补全。
	// 返回值第二项是 degraded（非 queued）⇒ 断言落在「行真进了 admitted 队列」。
	if _, _, err := svc.InjectInput(ctx, "s1", "暂停期间补充：重点看 inode", false, identity.Viewer{}); err != nil {
		t.Fatalf("暂停期间输入应接受: %v", err)
	}
	queued, err := repo.ListAdmittedInputs(ctx, db, "s1")
	if err != nil || len(queued) == 0 || !strings.Contains(queued[0].Content, "inode") {
		t.Fatalf("暂停期间输入应入队: rows=%+v err=%v", queued, err)
	}

	got, err = svc.Resume(ctx, "s1")
	if err != nil {
		t.Fatalf("已暂停应可继续: %v", err)
	}
	if got.Status != model.SessionRunning {
		t.Fatalf("继续后状态应为 running，实得 %s", got.Status)
	}
	// 幂等：running 上再继续不报错（暂停尚未在波次边界生效的窗口）。
	if again, err := svc.Resume(ctx, "s1"); err != nil || again.Status != model.SessionRunning {
		t.Fatalf("running 上继续应幂等, status=%v err=%v", again, err)
	}
}

func TestPauseRejectsNonChain(t *testing.T) {
	svc, db, ctx := pauseTestDB(t)
	_ = repo.CreateSession(ctx, db, &model.Session{
		SessionID: "s2", CaseID: "c2", Entry: "incident", Status: model.SessionRunning,
	})
	if _, err := svc.Pause(ctx, "s2"); err == nil || !strings.Contains(err.Error(), "工作流") {
		t.Fatalf("非链会话暂停应报仅工作流支持，实得 %v", err)
	}
}

func TestPauseResumeWrongState(t *testing.T) {
	svc, db, ctx := pauseTestDB(t)
	_ = repo.CreateSession(ctx, db, &model.Session{
		SessionID: "s3", CaseID: "c3", Entry: "chain", Status: model.SessionSucceeded,
	})
	if _, err := svc.Pause(ctx, "s3"); err == nil || !strings.Contains(err.Error(), "仅运行中") {
		t.Fatalf("终态暂停应报 stale，实得 %v", err)
	}
	if _, err := svc.Resume(ctx, "s3"); err == nil || !strings.Contains(err.Error(), "仅已暂停") {
		t.Fatalf("终态继续应报 stale，实得 %v", err)
	}
}
