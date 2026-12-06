package repo

// 通知扫描兜底与反馈/授权域的行为判定（覆盖率补齐批次）：
//
// 钉的是**幂等游标口径**：
//  1. 终态通知游标：MarkSessionOutcomeNotified 落标记；ListSessionsUnnotifiedOutcome
//     只取「终态 ∧ 未标记 ∧ updated_at ≥ since」，按 updated_at 升序；
//  2. SessionHasFailedStep：会话存在 failed 环节（needs_review 的确定性重算判据）；
//  3. MarkSessionNeedsReview 落 needs_review 标记；
//  4. 事件级推送标记用**列**（notified_at）而非 payload LIKE（payload 列在
//     SQLite/PG 侧分别是 BLOB/bytea，文本匹配不可移植）；
//  5. 反馈列表新→旧 + limit 回落钳制；
//  6. CreateSessionGrant 幂等：同会话同 grant_key 重复授予**保留首任操作者**
//     （授权写失败会把已放行的审批回滚成 500）。

import (
	"errors"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：终态通知游标的标记与扫描口径。
func TestSessionOutcomeNotificationCursor(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now().Truncate(time.Second)
	for _, s := range []struct {
		id     string
		status string
	}{
		{"s-done", model.SessionSucceeded},
		{"s-failed", model.SessionFailed},
		{"s-live", model.SessionRunning},
	} {
		row := &model.Session{SessionID: s.id, CaseID: "c", Status: s.status}
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		// UpdateColumn 而非 Update：autoUpdateTime 会覆盖显式值（同 repo_session_test.go 的说明）。
		if err := db.Model(&model.Session{}).Where("session_id = ?", s.id).UpdateColumn("updated_at", base).Error; err != nil {
			t.Fatal(err)
		}
	}
	pending, err := ListSessionsUnnotifiedOutcome(ctx, db, base.Add(-time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 {
		t.Fatalf("只应返终态且未标记的会话: %d", len(pending))
	}
	for _, s := range pending {
		if s.Status == model.SessionRunning {
			t.Fatalf("非终态不得入扫描集: %+v", s)
		}
	}
	// 落标记后移出扫描集
	if err := MarkSessionOutcomeNotified(ctx, db, "s-done", time.Now()); err != nil {
		t.Fatal(err)
	}
	pending, err = ListSessionsUnnotifiedOutcome(ctx, db, base.Add(-time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].SessionID != "s-failed" {
		t.Fatalf("标记后应移出扫描集: %+v", pending)
	}
}

// 判据 2：failed 环节判据与 needs_review 标记。
func TestSessionHasFailedStepAndNeedsReviewMark(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := db.Create(&model.Session{SessionID: "s1", CaseID: "c", Status: model.SessionFailed}).Error; err != nil {
		t.Fatal(err)
	}
	has, err := SessionHasFailedStep(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if has {
		t.Fatal("无 failed 环节时不得判为有")
	}
	if err := db.Create(&model.CaseStep{SessionID: "s1", CaseID: "c", Status: "failed"}).Error; err != nil {
		t.Fatal(err)
	}
	has, err = SessionHasFailedStep(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if !has {
		t.Fatal("存在 failed 环节应判为有")
	}
	if err := MarkSessionNeedsReview(ctx, db, "s1"); err != nil {
		t.Fatal(err)
	}
	var row model.Session
	if err := db.Where("session_id = ?", "s1").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if !row.NeedsReview {
		t.Fatal("needs_review 标记应落库")
	}
}

// 判据 3：事件级推送标记用列（notified_at）判据，不用 payload 文本匹配。
func TestEventNotificationColumnMarkers(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	mk := func(typ string) model.Event {
		e := model.Event{Type: typ, Payload: MustPayload(map[string]string{"k": "v"}), CreatedAt: base}
		if err := db.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
		return e
	}
	violation := mk("tool_identity_violation")
	approval := mk("approval_requested")
	mk("other_type")

	violations, err := ListUnnotifiedIdentityViolations(ctx, db, base.Add(-time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) != 1 || violations[0].ID != violation.ID {
		t.Fatalf("应只返身份违规事件: %+v", violations)
	}
	requests, err := ListUnnotifiedApprovalRequests(ctx, db, base.Add(-time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].ID != approval.ID {
		t.Fatalf("应只返审批请求事件: %+v", requests)
	}
	// 落标记后移出扫描集
	if err := MarkEventNotified(ctx, db, violation.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	violations, err = ListUnnotifiedIdentityViolations(ctx, db, base.Add(-time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) != 0 {
		t.Fatalf("标记后应移出扫描集: %+v", violations)
	}
}

// 判据 4：反馈列表新→旧 + limit 回落钳制。
func TestListFeedbackOrderAndClamp(t *testing.T) {
	db, ctx := repoFixture(t)
	for i := 0; i < 3; i++ {
		if err := CreateFeedback(ctx, db, &model.Feedback{
			SessionID: "s1", Kind: "helpful", Comment: "很好",
		}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := ListFeedback(ctx, db, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("应返 3 条: %d", len(all))
	}
	if all[0].ID <= all[2].ID {
		t.Fatalf("应按 id 倒序（新→旧）: %+v", all)
	}
	def, err := ListFeedback(ctx, db, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(def) != 3 {
		t.Fatalf("非正 limit 应回落 50: %d", len(def))
	}
}

// TestTriageFeedback 治理态：open 过滤含存量空串、resolved 过滤、缺行 404 哨兵、状态闭集。
func TestTriageFeedback(t *testing.T) {
	db, ctx := repoFixture(t)
	f := &model.Feedback{SessionID: "s1", Kind: "issue", Comment: "报告空壳"}
	if err := CreateFeedback(ctx, db, f); err != nil {
		t.Fatal(err)
	}
	if f.Status != "open" {
		t.Fatalf("create 缺省 status 应 open: %q", f.Status)
	}
	opens, err := ListFeedback(ctx, db, 50, "open")
	if err != nil || len(opens) != 1 {
		t.Fatalf("open 过滤应含该行: %v %d", err, len(opens))
	}
	// 稍后处理（0.13.0）：open+24h → snoozed 过滤命中、open 排除；snooze=0 清空后回 open。
	snoozed, err := TriageFeedback(ctx, db, f.ID, "open", "alice", "稍后看", 24)
	if err != nil {
		t.Fatalf("snooze: %v", err)
	}
	if snoozed.SnoozeUntil == nil || !snoozed.SnoozeUntil.After(time.Now()) {
		t.Fatalf("snooze_until 应为未来: %+v", snoozed.SnoozeUntil)
	}
	if got, _ := ListFeedback(ctx, db, 50, "snoozed"); len(got) != 1 {
		t.Fatalf("snoozed 过滤应 1: %d", len(got))
	}
	if got, _ := ListFeedback(ctx, db, 50, "open"); len(got) != 0 {
		t.Fatalf("稍后行不应算 open: %d", len(got))
	}
	cleared, err := TriageFeedback(ctx, db, f.ID, "open", "alice", "稍后看", 0)
	if err != nil || cleared.SnoozeUntil != nil {
		t.Fatalf("清除稍后: %v / %+v", err, cleared.SnoozeUntil)
	}
	if got, _ := ListFeedback(ctx, db, 50, "open"); len(got) != 1 {
		t.Fatalf("清除后应回 open: %d", len(got))
	}

	row, err := TriageFeedback(ctx, db, f.ID, "resolved", "alice", "已修模板闸", 0)
	if err != nil {
		t.Fatalf("triage: %v", err)
	}
	if row.Status != "resolved" || row.Assignee != "alice" || row.TriageNote != "已修模板闸" {
		t.Fatalf("triage 回写不符: %+v", row)
	}
	if opens, _ := ListFeedback(ctx, db, 50, "open"); len(opens) != 0 {
		t.Fatalf("resolved 后 open 过滤应空: %d", len(opens))
	}
	if resolved, _ := ListFeedback(ctx, db, 50, "resolved"); len(resolved) != 1 {
		t.Fatalf("resolved 过滤应 1: %d", len(resolved))
	}
	if _, err := TriageFeedback(ctx, db, f.ID, "bogus", "", "", 0); !errors.Is(err, ErrFeedbackStatusInvalid) {
		t.Fatalf("非法 status 应 ErrFeedbackStatusInvalid: %v", err)
	}
	if _, err := TriageFeedback(ctx, db, f.ID+999, "open", "", "", 0); !errors.Is(err, ErrFeedbackNotFound) {
		t.Fatalf("缺行应 ErrFeedbackNotFound: %v", err)
	}
}

// 判据 5：会话同类授权幂等——重复授予保留首任操作者。
func TestCreateSessionGrantIsIdempotent(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := CreateSessionGrant(ctx, db, &model.SessionGrant{
		SessionID: "s1", GrantKey: "kill", Approver: "alice", RiskLevel: 3,
	}); err != nil {
		t.Fatal(err)
	}
	// 重复授予同键：幂等成功且保留首任操作者
	if err := CreateSessionGrant(ctx, db, &model.SessionGrant{
		SessionID: "s1", GrantKey: "kill", Approver: "bob", RiskLevel: 4,
	}); err != nil {
		t.Fatalf("重复授予应幂等成功（不得把已放行的审批回滚成 500）: %v", err)
	}
	got, err := GetSessionGrant(ctx, db, "s1", "kill")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("授权应存在")
	}
	if got.Approver != "alice" {
		t.Fatalf("应保留首任操作者: %q", got.Approver)
	}
	if got.RiskLevel != 3 {
		t.Fatalf("应保留首任风险级别: %d", got.RiskLevel)
	}
	// 换 grant_key 是独立授权
	if err := CreateSessionGrant(ctx, db, &model.SessionGrant{
		SessionID: "s1", GrantKey: "restart", Approver: "bob",
	}); err != nil {
		t.Fatal(err)
	}
	other, err := GetSessionGrant(ctx, db, "s1", "restart")
	if err != nil {
		t.Fatal(err)
	}
	if other == nil || other.Approver != "bob" {
		t.Fatalf("换键应是独立授权: %+v", other)
	}
	// 不存在的授权 ⇒ (nil, nil)
	none, err := GetSessionGrant(ctx, db, "s1", "ghost")
	if err != nil || none != nil {
		t.Fatalf("无授权应返 (nil, nil): %+v %v", none, err)
	}
}
