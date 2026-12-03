package scheduler_test

// 批次五百四十四补充判据：挂起期的会话状态迁移**零行**（他方已处理）时的行为。
//
// 零行不是故障：并发取消/超时已把会话迁走，本方的前置态不匹配 ⇒ 条件迁移零行。
// 本轮必须照常走完（提问单已提交、答复已到 ⇒ 答案回传不受影响），且会话状态以库内
// 现值为准——**不许**为了「让状态对上」而覆盖他方已落的终态。

import (
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestAskUserBySessionZeroRowTransitionKeepsFlow(t *testing.T) {
	f := newFixture(t, time.Minute)
	db := f.db
	// 会话不在 running ⇒ 进入等待审批态的条件迁移必然零行（他方已处理）。
	sess := &model.Session{SessionID: "s-au-4", CaseID: "c-au-4", Status: "created", Host: "h4", Creator: "murph"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	type res struct {
		answer, outcome string
		err             error
	}
	done := make(chan res, 1)
	go func() {
		a, o, err := f.sched.AskUserBySession(t.Context(), "s-au-4", "继续吗？", "默认继续", []string{"继续", "停"})
		done <- res{a, o, err}
	}()
	row := waitAskRow(t, f, "s-au-4")
	if _, err := f.gate.Decide(t.Context(), row.ApprovalID, model.ApprovalApproved, "murph", "继续", "", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("零行迁移不应阻断本轮: %v", r.err)
		}
		if r.outcome != "answered" || r.answer != "继续" {
			t.Fatalf("答案回传不符: %s %q", r.outcome, r.answer)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("挂起未在决策后收敛")
	}
	// 会话状态以库内现值为准（本方不得覆盖他方已落的终态）。
	fresh, err := repo.GetSession(t.Context(), db, "s-au-4")
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Status != model.SessionCreated {
		t.Fatalf("零行迁移不得改写会话状态，实际 %q", fresh.Status)
	}
}
