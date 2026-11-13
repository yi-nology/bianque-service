// A22 竞态收口单测（2026-11-13）：Cancel 条件更新落空后的裁决单源——
// 已 cancelled（协作信号抢先迁）=取消达成按成功返回；其它状态=真变了报 stale。
// 竞态窗口本身（信号与 Update 之间）无法同步单测复刻（信号异步），裁决逻辑本身
// 可用真库态直接钉：这正是把判定抽成 cancelRaceOutcome 单源的测试价值。
package session

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func cancelRaceDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCancelRaceOutcome(t *testing.T) {
	ctx := context.Background()
	db := cancelRaceDB(t)

	// 已被协作信号抢先迁 cancelled ⇒ 取消达成，按成功返回（A22 抖动的正修语义）。
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "r1", CaseID: "c1",
		Status: model.SessionCancelled})
	got, accepted, err := cancelRaceOutcome(ctx, db, "r1", "stale")
	if err != nil {
		t.Fatalf("已 cancelled 应按成功返回（取消已达成），实得 err=%v", err)
	}
	if accepted {
		t.Fatalf("同步达成不应是受理态 accepted=%v", accepted)
	}
	if got == nil || got.Status != model.SessionCancelled {
		t.Fatalf("应返回 cancelled 会话，实得 %+v", got)
	}

	// 恰逢批准转 running（状态真变了）⇒ 仍报 stale 让调用方重试。
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "r2", CaseID: "c2",
		Status: model.SessionRunning})
	_, _, err = cancelRaceOutcome(ctx, db, "r2", "状态已变化，请重试取消")
	if err == nil {
		t.Fatal("非 cancelled 终态应报 stale")
	}
	// 错误面断言：stale 必须带状态变化语义（不是静默成功、不是其它错误）。
	if !strings.Contains(err.Error(), "状态已变化") {
		t.Fatalf("stale 应带状态变化语义，实得 %v", err)
	}

	// 会话不存在（GetSession 失败）⇒ 不得谎报成功，保持 stale 兜底。
	_, _, err = cancelRaceOutcome(ctx, db, "missing", "状态已变化")
	if err == nil {
		t.Fatal("读不到会话不得按成功返回")
	}
}
