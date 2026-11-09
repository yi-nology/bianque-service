package queue

// 批次五百四十五补充判据：滞留环节**结算写失败**时的留痕。
//
// 结算失败不阻断收敛（会话终态照落），但必须留痕 + 计数——否则残留环节行仍在库里
// 而面板上什么都看不到（诊断面 sessions.orphan_steps 是它的体检面）。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestFinalizeBudgetExhaustedOrphanSettleFailureLeavesTrace 结算写失败 ⇒ 留痕，
// 且**不阻断**收敛（会话终态照落）。
func TestFinalizeBudgetExhaustedOrphanSettleFailureLeavesTrace(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionRunning)
	admitInput(t, db, "s1", "甲")
	// 砸掉环节表 ⇒ 滞留环节结算写失败（会话终态写与排队结算面不受影响）。
	if err := db.Exec("DROP TABLE bq_case_step").Error; err != nil {
		t.Fatal(err)
	}
	got, err := q.FinalizeBudgetExhausted(ctx, db, sess, nil, "continuation_budget_exhausted")
	if err != nil {
		t.Fatalf("结算失败不应阻断收敛: %v", err)
	}
	if got != model.SessionSucceeded {
		t.Fatalf("预算收敛应落 succeeded，实际 %q", got)
	}
	if !strings.Contains(core.logDump(), "滞留环节结算失败") {
		t.Fatalf("结算失败必须留痕，实际 log=%q", core.logDump())
	}
}
