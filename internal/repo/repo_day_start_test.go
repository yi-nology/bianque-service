package repo

// 「当日零点」的判定面（批次三百八十一 · D2 修复）：
//
// 缺陷本体：`CountSessionsByTeamToday` 原先写 `time.Now().Local().Truncate(24 * time.Hour)`
// ⇒ `Truncate` 落在**绝对时间**上（Go zero time = 公元 1 年 **UTC** 零点）⇒ 24h 的整数倍
// 是 **UTC 午夜** ⇒ 本仓 UTC+8 下窗口起点实为**当地 08:00** ⇒ 团队日配额闸
// **漏算当地 00:00–08:00 创建的会话**（配额最多松 8 小时/天）。
//
// 判据钉两件事：
//  1. `localDayStart` 的**纯函数性质**（任意时刻 → 其所在本地日的 00:00:00）——
//     确定性，不依赖运行时刻；
//  2. **回归面**：当天**当地 00:30** 创建的会话必须计入「今日」计数
//     （旧实现下不计入 ⇒ 这条会红）。

import (
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestLocalDayStartReturnsLocalMidnight(t *testing.T) {
	cases := []time.Time{
		time.Date(2026, 10, 21, 0, 0, 0, 0, time.Local),
		time.Date(2026, 10, 21, 0, 0, 1, 0, time.Local),
		time.Date(2026, 10, 21, 0, 30, 0, 0, time.Local),
		time.Date(2026, 10, 21, 8, 0, 0, 0, time.Local),
		time.Date(2026, 10, 21, 23, 59, 59, 999999999, time.Local),
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local),
		time.Date(2026, 12, 31, 23, 0, 0, 0, time.Local),
	}
	for _, in := range cases {
		got := localDayStart(in)
		want := time.Date(in.Year(), in.Month(), in.Day(), 0, 0, 0, 0, in.Location())
		if !got.Equal(want) {
			t.Fatalf("localDayStart(%v) = %v，期望 %v", in, got, want)
		}
		if got.Hour() != 0 || got.Minute() != 0 || got.Second() != 0 || got.Nanosecond() != 0 {
			t.Fatalf("localDayStart(%v) 应落在零点，实际 %v", in, got)
		}
	}
	// 跨日边界：23:59:59.999 与次日 00:00 属**同一天**的零点（不得回退一天）。
	late := time.Date(2026, 10, 21, 23, 59, 59, 999999999, time.Local)
	if got := localDayStart(late); got.Day() != 21 {
		t.Fatalf("当日 23:59:59.999 的零点应仍在 21 日，实际 %v", got)
	}
}

func TestCountSessionsByTeamTodayIncludesLocalEarlyMorning(t *testing.T) {
	// **回归面**：当天**当地 00:30** 创建的会话必须计入「今日」。
	// 旧实现（Truncate 24h ⇒ UTC 午夜 ⇒ 本地 08:00）下它**不计入** ⇒ 这条会红。
	//
	// 注：SQL 条件只有 `created_at >= start`（**无上界**）⇒ 即便此刻早于 00:30，
	// 该时间戳仍会被计入 ⇒ 本用例**不依赖运行时刻**。
	db, ctx := repoFixture(t)
	// ⚠️ 夹具必须**独立于被测函数**计算：若用 `localDayStart(now)` 造「当地 00:30」，
	// 变异 localDayStart 时夹具会**跟着变**（early 也变成 08:30）⇒ 计数仍为 1
	// ⇒ **判据自指、失去区分力**（实测：变异验证首版三条变异全「红在别处」）。
	// ⇒ 这里直接用 time.Date 造「当天 00:30」「昨天 00:30」。
	now := time.Now()
	early := time.Date(now.Year(), now.Month(), now.Day(), 0, 30, 0, 0, now.Location())
	yesterday := time.Date(now.Year(), now.Month(), now.Day()-1, 0, 30, 0, 0, now.Location())

	seedSessionRow(t, db, "s-early", "alice", model.SessionSucceeded, time.Time{})
	seedSessionRow(t, db, "s-yesterday", "alice", model.SessionSucceeded, time.Time{})
	// 用 UpdateColumn 写这两列：跳过 hooks 与 autoUpdateTime，值逐字落库。
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-early").
		Updates(map[string]any{"team_id": "team-1"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-early").
		UpdateColumn("created_at", early).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-yesterday").
		Updates(map[string]any{"team_id": "team-1"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-yesterday").
		UpdateColumn("created_at", yesterday).Error; err != nil {
		t.Fatal(err)
	}

	n, err := CountSessionsByTeamToday(ctx, db, "team-1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("当天当地 00:30 的会话应计入今日计数（旧实现漏算 ⇒ 实得 %d，期望 1）", n)
	}
}
