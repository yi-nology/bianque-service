package repo_test

// PG 方言的「当日零点」判据（批次三百八十二 · D2 修复）：
//
// # 为什么必须单独在 PG 上跑一条
//
// **SQLite 的时间列是字符串比较**（glebarez/sqlite 把 time.Time 存成带偏移的文本）⇒
// `created_at >= ?` 走的是**字面序**：本地 00:30 的文本 "…00:30:00+08:00" 与
// UTC 零点的 "…00:00:00+00:00" 比较，**字面序恰好成立** ⇒ 跨时区偏移的缺陷
// 在 SQLite 下**被巧合掩盖**（实测：变异「localDayStart 用 UTC 零点」在 SQLite 下
// 测不出来）。PG 的时间列是真 timestamp ⇒ 同一缺陷**可观测**。
//
// ⇒ 修复的判据面必须**双方言各钉一条**。

import (
	"context"
	"os"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestCountSessionsByTeamTodayPostgres(t *testing.T) {
	dsn := os.Getenv("BQ_PG_DSN")
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 方言判定")
	}
	db, err := openPostgres(dsn)
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	ctx := context.Background()
	if err := repo.Migrate(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	const sid = "sess-pg-daystart"
	_ = db.Where("session_id = ?", sid).Delete(&model.Session{}).Error

	now := time.Now()
	early := time.Date(now.Year(), now.Month(), now.Day(), 0, 30, 0, 0, now.Location())
	yesterday := time.Date(now.Year(), now.Month(), now.Day()-1, 0, 30, 0, 0, now.Location())

	if err := db.Create(&model.Session{
		SessionID: sid, CaseID: "pg-daystart", Creator: "alice",
		Status: model.SessionSucceeded, Entry: "incident", Title: "pg day start",
		TeamID: "team-pg-1",
	}).Error; err != nil {
		t.Fatalf("落会话失败: %v", err)
	}
	defer func() {
		_ = db.Where("session_id = ?", sid).Delete(&model.Session{}).Error
	}()
	// UpdateColumn：跳过 hooks 与 autoUpdateTime，created_at 逐字落库。
	if err := db.Model(&model.Session{}).Where("session_id = ?", sid).
		UpdateColumn("created_at", early).Error; err != nil {
		t.Fatal(err)
	}

	n, err := repo.CountSessionsByTeamToday(ctx, db, "team-pg-1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("当天当地 00:30 的会话应计入今日计数（PG 是真时间比较 ⇒ 旧实现必漏），得 %d", n)
	}

	// 昨天 00:30 的会话不应计入。
	if err := db.Model(&model.Session{}).Where("session_id = ?", sid).
		UpdateColumn("created_at", yesterday).Error; err != nil {
		t.Fatal(err)
	}
	n, err = repo.CountSessionsByTeamToday(ctx, db, "team-pg-1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("昨天当地 00:30 的会话不应计入今日计数，得 %d", n)
	}
}
