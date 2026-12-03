package queue

// 批次五百四十四：预算收敛的终态写改双起点后，补齐**修复路径**的判据。
//
// 缺口形态：预算尽的收敛写此前只认 running 一个起点（与成功/失败收尾同款），而
// 「等待审批态」是审批/提问挂起的唯一停留点——挂起期的会话状态迁移写一旦丢失，
// 会话就永久滞留在该态 ⇒ 终态写零行 ⇒ 会话永不入终态。改双起点后，从滞留态
// 收敛是**修复路径**（正常路径恒不走）⇒ 必须留痕（不报警 ≠ 不留痕）。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestFinalizeBudgetExhaustedConvergesStalledWaitingSession 预算收敛：会话滞留在
// waiting_approval 时终态仍要落得住，且走修复路径必须留痕。
func TestFinalizeBudgetExhaustedConvergesStalledWaitingSession(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionWaitingApproval)
	admitInput(t, db, "s1", "甲")

	got, err := q.FinalizeBudgetExhausted(ctx, db, sess, nil, "continuation_budget_exhausted")
	if err != nil {
		t.Fatalf("预算收敛不应报错: %v", err)
	}
	if got != model.SessionSucceeded {
		t.Fatalf("滞留等待审批态的预算收敛应落 succeeded，实际 %q —— "+
			"只认 running 起点的终态写会零行 ⇒ 会话永不入终态", got)
	}
	row := getSession(t, db, "s1")
	if row.Status != model.SessionSucceeded {
		t.Fatalf("库内终态应为 succeeded，实际 %q", row.Status)
	}
	if !strings.Contains(core.warnDump(), "等待审批态") {
		t.Fatalf("从滞留等待审批态收敛属修复路径，必须留痕（warn），实际 %q", core.warnDump())
	}
}
