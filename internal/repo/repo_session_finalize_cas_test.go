package repo_test

// FinalizeSession 的 CAS 语义（批次三百七十四 · P3-c 缺陷修复的回归面）：
//
// 缺陷本体：此前终报写入**无条件**、状态迁移**有条件** ⇒ 调用方把「条件迁移零行」
// 当 CAS 用时，**loser 仍会覆写 winner 的终报**（recovery 三处调用方全部如此）。
// 修法：终报两列与 status 并入同一条带 from 条件的 UPDATE。
//
// 本文件钉住**三条判据**（每条对应一种调用形态）：
//  1. 条件迁移零行 ⇒ 终报**不被覆写**（回归本体）；
//  2. from/to 同值 ⇒ 仍能「只刷报告列、不动终态」（普通写边界的既有形态不被伤）；
//  3. from 空（不限前置态）⇒ 终报与终态无条件落库（无条件模式语义不变）。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func strPtrCAS(s string) *string { return &s }

// 判据 1：零行迁移不得覆写既有终报（winner 的终报必须活下来）。
func TestFinalizeSessionZeroRowsKeepsWinnerReport(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	if err := repo.CreateSession(ctx, db, &model.Session{
		SessionID: "sess-cas-1", CaseID: "c", Entry: "incident", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	// winner 先收敛（running → failed）
	ok, err := repo.FinalizeSession(ctx, db, "sess-cas-1", model.SessionRunning, model.SessionFailed,
		"## 会话失败\n\nWINNER 文案", nil)
	if err != nil || !ok {
		t.Fatalf("winner 收敛应命中: ok=%v err=%v", ok, err)
	}
	// loser：前置态不匹配 ⇒ 零行
	ok2, err := repo.FinalizeSession(ctx, db, "sess-cas-1", model.SessionRunning, model.SessionSucceeded,
		"## 会话失败\n\nLOSER 文案", strPtrCAS(`{"loser":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if ok2 {
		t.Fatal("loser 条件迁移应为零行（他方已处理）")
	}
	got, err := repo.GetSession(ctx, db, "sess-cas-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.FinalReport != "## 会话失败\n\nWINNER 文案" {
		t.Fatalf("零行迁移方不得覆写 winner 终报: %q", got.FinalReport)
	}
	if got.FinalReportJSON != "" {
		t.Fatalf("零行迁移方不得写协议投影: %q", got.FinalReportJSON)
	}
	if got.Status != model.SessionFailed {
		t.Fatalf("状态不得被零行迁移改动: %s", got.Status)
	}
}

// 判据 2：from/to 同值 = 「只刷报告列、不动终态」（既有形态不被本次修复伤）。
func TestFinalizeSessionSameStatusRefreshesReportOnly(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	if err := repo.CreateSession(ctx, db, &model.Session{
		SessionID: "sess-cas-2", CaseID: "c", Entry: "incident", Status: model.SessionRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.FinalizeSession(ctx, db, "sess-cas-2", model.SessionRunning, model.SessionSucceeded,
		"## 恢复成功", strPtrCAS(`{"round":2}`)); err != nil {
		t.Fatal(err)
	}
	// 同值刷新：只改报告列与投影，终态不动
	ok, err := repo.FinalizeSession(ctx, db, "sess-cas-2", model.SessionSucceeded, model.SessionSucceeded,
		"## 会话失败", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("同值刷新应命中（前置态一致）")
	}
	got, err := repo.GetSession(ctx, db, "sess-cas-2")
	if err != nil {
		t.Fatal(err)
	}
	if got.FinalReport != "## 会话失败" {
		t.Fatalf("同值刷新应写报告列: %q", got.FinalReport)
	}
	if got.FinalReportJSON != "" {
		t.Fatalf("文案轮应清协议投影: %q", got.FinalReportJSON)
	}
	if got.Status != model.SessionSucceeded {
		t.Fatalf("同值刷新不得改终态: %s", got.Status)
	}
}

// 判据 3：from 空 = 不限前置态 ⇒ 终报与终态无条件落库（无条件模式语义不变）。
func TestFinalizeSessionUnconditionalFromWritesReport(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	if err := repo.CreateSession(ctx, db, &model.Session{
		SessionID: "sess-cas-3", CaseID: "c", Entry: "incident", Status: model.SessionRunning,
	}); err != nil {
		t.Fatal(err)
	}
	ok, err := repo.FinalizeSession(ctx, db, "sess-cas-3", "", model.SessionSucceeded,
		"## 无条件收尾", strPtrCAS(`{"u":1}`))
	if err != nil || !ok {
		t.Fatalf("无条件模式应命中: ok=%v err=%v", ok, err)
	}
	got, err := repo.GetSession(ctx, db, "sess-cas-3")
	if err != nil {
		t.Fatal(err)
	}
	if got.FinalReport != "## 无条件收尾" || got.FinalReportJSON != `{"u":1}` {
		t.Fatalf("无条件模式应双写终报: md=%q json=%q", got.FinalReport, got.FinalReportJSON)
	}
	if got.Status != model.SessionSucceeded {
		t.Fatalf("无条件模式应迁终态: %s", got.Status)
	}
}
