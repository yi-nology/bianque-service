package queue

// 批次五百四十五：预算尽的收敛也是一条真终态路径 ⇒ 滞留环节行必须同款收口。
//
// 取消/成功/失败/超时四条终态路径都有兜底（收尾面 settleOrphanSteps），预算尽这条
// 在队列包自己落终态（收尾面够不着）——缺同款 = 同族两处一种纪律一种没有。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TestFinalizeBudgetExhaustedSettlesOrphanSteps 预算收敛：滞留环节行必须收口。
func TestFinalizeBudgetExhaustedSettlesOrphanSteps(t *testing.T) {
	db := openMem(t)
	core := newFakeCore(db)
	q := New(core)
	ctx := context.Background()
	sess := newSession(t, db, "s1", model.SessionRunning)
	admitInput(t, db, "s1", "甲")
	// 一条滞留环节行（created/running 皆可——两类都是迁移写丢失的残留）。
	if err := db.Create(&model.CaseStep{SessionID: "s1", CaseID: sess.CaseID,
		Seq: 1, AgentSlug: "k8sgpt", Status: "running"}).Error; err != nil {
		t.Fatal(err)
	}

	got, err := q.FinalizeBudgetExhausted(ctx, db, sess, nil, "continuation_budget_exhausted")
	if err != nil {
		t.Fatalf("预算收敛不应报错: %v", err)
	}
	if got != model.SessionSucceeded {
		t.Fatalf("预算收敛应落 succeeded，实际 %q", got)
	}
	var live int64
	if err := db.Model(&model.CaseStep{}).
		Where("session_id = ? AND status IN ?", "s1", []string{"created", "running"}).Count(&live).Error; err != nil {
		t.Fatal(err)
	}
	if live != 0 {
		t.Fatalf("预算收敛必须收口滞留环节行，实际残留 %d 行", live)
	}
	// 结算真的发生 ⇒ 留痕。
	if !strings.Contains(core.warnDump(), "滞留环节") {
		t.Fatalf("结算滞留环节必须留痕，实际 warn=%q", core.warnDump())
	}
	// 队列结算不受影响（排队条目仍被明示结算）。
	if rows, err := repo.ListAdmittedInputs(ctx, db, "s1"); err != nil || len(rows) != 0 {
		t.Fatalf("预算收敛应结算排队条目: rows=%d err=%v", len(rows), err)
	}
}
