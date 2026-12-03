package repo

// 会话目标驻留（P3-1）与会话零散列写入的行为判定（覆盖率补齐批次）：
//
// repo_session_input_test.go 已覆盖排队输入的准入/消费/结算/接管/置顶/移除；
// 本文件只补**目标驻留面**与**零散列写面**：
//  1. SetSessionTarget 的三条分支：已有 active 目标 ⇒ **覆写 objective 但保持
//     iteration**，且清空 next_action / last_verdict（重设目标即换题）；
//     无 active 目标 ⇒ 新建行（iteration 从零）；cancelled/completed 后重设 ⇒
//     重新激活（新一轮从零计）；
//  2. GetActiveTarget：无 active ⇒ (nil, nil)；多条时取最新（id DESC）；
//  3. TransitionSessionTarget 的条件迁移（CAS）与**按需写列**：
//     iterDelta≠0 ⇒ iteration 累加；iterDelta=0 ⇒ iteration 不动；
//     nextAction 非空 **或** to==completed ⇒ 才写 next_action（completed 时写空串
//     = 清除）；verdict 非空 ⇒ 才写 last_verdict（空 = 不动）；
//  4. ListEventsByTypeGt 的游标尾随（type + id>after，id ASC）；
//  5. SetSessionThinking / AddSessionAutoContinues（原子累加）/ SetSessionDeadline
//     （nil = 清除）；
//  6. isBusyErr 的判定面：只认两个精确 SQLite 英文文案（已知技术债，勿改判定式）。

import (
	"errors"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：SetSessionTarget 的三条分支。
func TestSetSessionTargetBranches(t *testing.T) {
	db, ctx := repoFixture(t)

	// 无 active 目标 ⇒ 新建
	first, err := SetSessionTarget(ctx, db, "s1", "目标甲")
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != TargetActive || first.Objective != "目标甲" || first.Iteration != 0 {
		t.Fatalf("新建目标应从零计轮: %+v", first)
	}

	// 已有 active 目标 ⇒ 覆写 objective、保持 iteration、清 next_action/last_verdict
	if _, err := TransitionSessionTarget(ctx, db, first.ID, TargetActive, TargetActive, 3, "下一步动作", "passed"); err != nil {
		t.Fatal(err)
	}
	second, err := SetSessionTarget(ctx, db, "s1", "目标乙")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("应复用既有 active 目标行: %+v", second)
	}
	if second.Objective != "目标乙" {
		t.Fatalf("objective 应被覆写: %q", second.Objective)
	}
	if second.Iteration != 3 {
		t.Fatalf("iteration 应保持（不因换题清零）: %d", second.Iteration)
	}
	if second.NextAction != "" || second.LastVerdict != "" {
		t.Fatalf("重设目标应清空 next_action/last_verdict: %+v", second)
	}

	// completed 后重设 ⇒ 重新激活且从零计
	if _, err := TransitionSessionTarget(ctx, db, first.ID, TargetActive, TargetCompleted, 0, "", ""); err != nil {
		t.Fatal(err)
	}
	third, err := SetSessionTarget(ctx, db, "s1", "目标丙")
	if err != nil {
		t.Fatal(err)
	}
	if third.ID == first.ID || third.Status != TargetActive || third.Iteration != 0 {
		t.Fatalf("completed 后重设应是新行且从零计轮: %+v", third)
	}
}

// 判据 2：GetActiveTarget 的降级与取最新。
func TestGetActiveTarget(t *testing.T) {
	db, ctx := repoFixture(t)
	got, err := GetActiveTarget(ctx, db, "s1")
	if err != nil || got != nil {
		t.Fatalf("无 active 目标应返 (nil, nil): %+v %v", got, err)
	}
	if _, err := SetSessionTarget(ctx, db, "s1", "甲"); err != nil {
		t.Fatal(err)
	}
	// 手工插一条更新的 active 行（模拟历史脏数据）⇒ 取 id DESC 最新
	if err := db.Create(&model.SessionTarget{SessionID: "s1", Status: TargetActive, Objective: "乙"}).Error; err != nil {
		t.Fatal(err)
	}
	got, err = GetActiveTarget(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Objective != "乙" {
		t.Fatalf("应取最新一条: %+v", got)
	}
	// cancelled 行不算 active
	if err := db.Model(&model.SessionTarget{}).Where("session_id = ?", "s1").
		Update("status", TargetCancelled).Error; err != nil {
		t.Fatal(err)
	}
	got, err = GetActiveTarget(ctx, db, "s1")
	if err != nil || got != nil {
		t.Fatalf("非 active 应返 (nil, nil): %+v %v", got, err)
	}
}

// 判据 3：TransitionSessionTarget 的 CAS 与按需写列。
func TestTransitionSessionTargetCASAndColumnWrites(t *testing.T) {
	db, ctx := repoFixture(t)
	row, err := SetSessionTarget(ctx, db, "s1", "目标")
	if err != nil {
		t.Fatal(err)
	}

	// 前置态不匹配 ⇒ 零行
	ok, err := TransitionSessionTarget(ctx, db, row.ID, TargetCompleted, TargetActive, 1, "x", "passed")
	if err != nil || ok {
		t.Fatalf("前置态不匹配应零行: ok=%v err=%v", ok, err)
	}

	// iterDelta≠0 ⇒ iteration 累加；next_action/verdict 非空 ⇒ 写入
	ok, err = TransitionSessionTarget(ctx, db, row.ID, TargetActive, TargetActive, 2, "下一步", "failed")
	if err != nil || !ok {
		t.Fatalf("前置态匹配应命中: ok=%v err=%v", ok, err)
	}
	got, err := GetActiveTarget(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Iteration != 2 {
		t.Fatalf("iteration 应累加: %d", got.Iteration)
	}
	if got.NextAction != "下一步" || got.LastVerdict != "failed" {
		t.Fatalf("非空应写入: %+v", got)
	}

	// iterDelta=0 ⇒ iteration 不动；verdict 空 ⇒ last_verdict 保持；next_action 空
	// 且 to≠completed ⇒ next_action 不动
	ok, err = TransitionSessionTarget(ctx, db, row.ID, TargetActive, TargetActive, 0, "", "")
	if err != nil || !ok {
		t.Fatalf("应命中: ok=%v err=%v", ok, err)
	}
	got, err = GetActiveTarget(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Iteration != 2 {
		t.Fatalf("iterDelta=0 时 iteration 不得变: %d", got.Iteration)
	}
	if got.LastVerdict != "failed" {
		t.Fatalf("verdict 空时不得清 last_verdict: %q", got.LastVerdict)
	}
	if got.NextAction != "下一步" {
		t.Fatalf("next_action 空且非 completed 时不得动: %q", got.NextAction)
	}

	// to==completed ⇒ next_action 被写（空串 = 清除）
	ok, err = TransitionSessionTarget(ctx, db, row.ID, TargetActive, TargetCompleted, 0, "", "")
	if err != nil || !ok {
		t.Fatalf("应命中: ok=%v err=%v", ok, err)
	}
	// 终态行不再是 active ⇒ GetActiveTarget 不再命中（降级口径）
	got, err = GetActiveTarget(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("completed 行不得再被当作 active 目标返回: %+v", got)
	}
	var done model.SessionTarget
	if err := db.WithContext(ctx).Where("id = ?", row.ID).First(&done).Error; err != nil {
		t.Fatal(err)
	}
	if done.Status != TargetCompleted {
		t.Fatalf("状态应迁至 completed: %s", done.Status)
	}
	if done.NextAction != "" {
		t.Fatalf("completed 时 next_action 应被清除: %q", done.NextAction)
	}
}

// 判据 4：按类型取 id>游标的事件（跨副本取消监视）。
func TestListEventsByTypeGt(t *testing.T) {
	db, ctx := repoFixture(t)
	var ids []uint64
	for i := 0; i < 3; i++ {
		e := &model.Event{Type: "cancel_requested", Payload: MustPayload(nil)}
		if err := db.Create(e).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	other := &model.Event{Type: "other", Payload: MustPayload(nil)}
	if err := db.Create(other).Error; err != nil {
		t.Fatal(err)
	}
	got, err := ListEventsByTypeGt(ctx, db, "cancel_requested", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("应只取该类型: %d", len(got))
	}
	if got[0].ID != ids[0] || got[2].ID != ids[2] {
		t.Fatalf("应按 id 升序: %+v", got)
	}
	tail, err := ListEventsByTypeGt(ctx, db, "cancel_requested", ids[0], 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 2 || tail[0].ID != ids[1] {
		t.Fatalf("游标应只取 id>after: %+v", tail)
	}
	lim, err := ListEventsByTypeGt(ctx, db, "cancel_requested", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(lim) != 1 {
		t.Fatalf("limit 应生效: %d", len(lim))
	}
}

// 判据 5：会话零散列写入（思考档位/自动续跑计数/墙钟锚点）。
func TestSessionMiscColumnWriters(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s1", "alice", model.SessionRunning, time.Time{})

	if err := SetSessionThinking(ctx, db, "s1", "deep"); err != nil {
		t.Fatal(err)
	}
	if err := AddSessionAutoContinues(ctx, db, "s1", 2); err != nil {
		t.Fatal(err)
	}
	if err := AddSessionAutoContinues(ctx, db, "s1", 3); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := SetSessionDeadline(ctx, db, "s1", &deadline); err != nil {
		t.Fatal(err)
	}

	got, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Thinking != "deep" {
		t.Fatalf("思考档位应落库: %q", got.Thinking)
	}
	if got.AutoContinues != 5 {
		t.Fatalf("自动续跑计数应累加: %d", got.AutoContinues)
	}
	if got.DeadlineAt == nil || !got.DeadlineAt.Equal(deadline) {
		t.Fatalf("墙钟锚点应落库: %v", got.DeadlineAt)
	}
	// nil = 清除
	if err := SetSessionDeadline(ctx, db, "s1", nil); err != nil {
		t.Fatal(err)
	}
	got, err = GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.DeadlineAt != nil {
		t.Fatalf("nil 应清除墙钟锚点: %v", got.DeadlineAt)
	}
}

// 判据 6：isBusyErr 只认两个精确 SQLite 英文文案（已知技术债，勿改判定式）。
func TestIsBusyErrRecognizesOnlySQLiteLockText(t *testing.T) {
	if !isBusyErr(errors.New("database is locked")) {
		t.Fatal("\"database is locked\" 应判为 busy")
	}
	if !isBusyErr(errors.New("database table is locked")) {
		t.Fatal("\"database table is locked\" 应判为 busy")
	}
	if !isBusyErr(errors.New("SQLITE_BUSY: database is locked (5)")) {
		t.Fatal("含文案的复合错误应判为 busy")
	}
	if isBusyErr(errors.New("no such table: bq_session")) {
		t.Fatal("无关错误不得判为 busy")
	}
	if isBusyErr(errors.New("database is corrupt")) {
		t.Fatal("\"database is corrupt\" 不得判为 busy")
	}
}
