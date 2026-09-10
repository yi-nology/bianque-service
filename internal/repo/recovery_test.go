package repo_test

// 恢复扫描与认领语义单测（双方言共用；SQLite :memory: 必跑，PG 见 pg_smoke_test.go）。
// 覆盖缺口：cluster/跨副本恢复依赖的 ListRunning / Claim / LastEventAt / FinalizeSession
// 此前无直接单测——LastEventAt 的 SQLite 字符串 MAX 曾导致恢复循环永远 continue。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func openMem(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := repo.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestClaimPendingSessionsDoubleClaim(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	s := &model.Session{SessionID: "sess-claim1", CaseID: "c1", Entry: "incident", Status: "created"}
	if err := repo.CreateSession(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	// A 认领成功
	got, err := repo.ClaimPendingSessions(ctx, db, "replica-a", 10)
	if err != nil || len(got) != 1 || got[0].Owner != "replica-a" {
		t.Fatalf("A 应认领: got=%+v err=%v", got, err)
	}
	// B 重复认领：owner 已是 A，零行
	gotB, err := repo.ClaimPendingSessions(ctx, db, "replica-b", 10)
	if err != nil || len(gotB) != 0 {
		t.Fatalf("B 不应认领他人会话: got=%+v err=%v", gotB, err)
	}
	// A 再认领：本人持有，仍可拉起（幂等）
	gotA2, err := repo.ClaimPendingSessions(ctx, db, "replica-a", 10)
	if err != nil || len(gotA2) != 1 {
		t.Fatalf("A 本人应可重复认领: got=%+v err=%v", gotA2, err)
	}
}

func TestListRunningSessionsOwnerFilter(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	mk := func(id, owner string) {
		if err := repo.CreateSession(ctx, db, &model.Session{
			SessionID: id, CaseID: "c", Entry: "incident", Status: "running", Owner: owner,
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk("sess-mine", "replica-a")
	mk("sess-orphan", "")
	mk("sess-theirs", "replica-b")
	if err := repo.CreateSession(ctx, db, &model.Session{
		SessionID: "sess-done", CaseID: "c", Entry: "incident", Status: "succeeded", Owner: "replica-a",
	}); err != nil {
		t.Fatal(err)
	}

	mine, err := repo.ListRunningSessions(ctx, db, "replica-a", 10)
	if err != nil {
		t.Fatal(err)
	}
	// 本副本 + 孤儿；不含他副本与终态
	if len(mine) != 2 {
		ids := make([]string, 0, len(mine))
		for _, s := range mine {
			ids = append(ids, s.SessionID+"/"+s.Owner)
		}
		t.Fatalf("ListRunningSessions 本副本应含 mine+orphan: %v", ids)
	}

	all, err := repo.ListAllRunningSessions(ctx, db, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("ListAllRunningSessions 应含全部 running（含他副本）: got=%d", len(all))
	}
}

func TestLastEventAtSQLiteStringMax(t *testing.T) {
	// 回归：glebarez SQLite 的 MAX(created_at) 以 string 返回，Scan *time.Time 会失败——
	// 此前恢复循环因此永远 continue，搁浅会话永不回收。
	db := openMem(t)
	ctx := context.Background()
	if err := repo.CreateSession(ctx, db, &model.Session{
		SessionID: "sess-ev", CaseID: "c", Entry: "incident", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	// 无事件 → 零值
	ts, err := repo.LastEventAt(ctx, db, "sess-ev")
	if err != nil || !ts.IsZero() {
		t.Fatalf("无事件应返回零值: ts=%v err=%v", ts, err)
	}
	if err := repo.InsertEvent(ctx, db, &model.Event{
		SessionID: "sess-ev", Type: "step_started", Level: "info",
		Payload: []byte(`{}`), CreatedAt: time.Now().Add(-2 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	ts2, err := repo.LastEventAt(ctx, db, "sess-ev")
	if err != nil {
		t.Fatalf("LastEventAt 解析失败（SQLite string MAX 回归）: %v", err)
	}
	if ts2.IsZero() || time.Since(ts2) < time.Hour {
		t.Fatalf("应返回约 2h 前的事件时间: %v", ts2)
	}
}

func TestFinalizeSessionSingleTx(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	if err := repo.CreateSession(ctx, db, &model.Session{
		SessionID: "sess-fin", CaseID: "c", Entry: "incident", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	ok, err := repo.FinalizeSession(ctx, db, "sess-fin", "running", "succeeded", "## done")
	if err != nil || !ok {
		t.Fatalf("Finalize 失败: ok=%v err=%v", ok, err)
	}
	s, err := repo.GetSession(ctx, db, "sess-fin")
	if err != nil || s.Status != "succeeded" || s.FinalReport != "## done" {
		t.Fatalf("报告与状态应同时落库: %+v err=%v", s, err)
	}
	// 二次 finalize：from 不匹配，0 行
	ok2, err := repo.FinalizeSession(ctx, db, "sess-fin", "running", "failed", "x")
	if err != nil || ok2 {
		t.Fatalf("重复 Finalize 应零行: ok=%v err=%v", ok2, err)
	}
}

func TestUpdateSessionStatusRace(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	if err := repo.CreateSession(ctx, db, &model.Session{
		SessionID: "sess-race", CaseID: "c", Entry: "incident", Status: "created",
	}); err != nil {
		t.Fatal(err)
	}
	okA, errA := repo.UpdateSessionStatus(ctx, db, "sess-race", "created", "running")
	okB, errB := repo.UpdateSessionStatus(ctx, db, "sess-race", "created", "running")
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	if !okA || okB {
		t.Fatalf("条件迁移应恰好一方命中: A=%v B=%v", okA, okB)
	}
}
