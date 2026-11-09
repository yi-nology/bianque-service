package hostdiag

// 诊断包「滞留环节行」自检面（批次五百四十五）。
//
// 为什么进诊断包：终态收敛会结算滞留环节行（created/running → failed），正常路径恒 0；
// 非零 = 有终态会话的环节行没被收口（结算写失败，或该会话走了没兜底的终态路径）——
// 这是**兜底机制自己的体检**，与「在等人决策」「等不到人了」是三种不同的状态，不能混。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func TestSessionsSectionOrphanSteps(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	seed := []struct {
		id, sessStatus string
	}{
		{"s-done-stuck", model.SessionSucceeded}, // 终态 + running 环节 ⇒ 滞留
		{"s-done-created", model.SessionFailed},  // 终态 + created 环节 ⇒ 滞留
		{"s-done-clean", model.SessionCancelled}, // 终态 + 已收口环节 ⇒ 不算
		{"s-live", model.SessionRunning},         // 非终态 + running 环节 ⇒ 不算（还在跑）
	}
	for _, s := range seed {
		if err := db.Create(&model.Session{SessionID: s.id, CaseID: "c-" + s.id, Status: s.sessStatus}).Error; err != nil {
			t.Fatal(err)
		}
	}
	steps := []struct {
		sessionID, status string
	}{
		{"s-done-stuck", "running"},
		{"s-done-created", "created"},
		{"s-done-clean", "succeeded"},
		{"s-live", "running"},
	}
	for _, st := range steps {
		if err := db.Create(&model.CaseStep{SessionID: st.sessionID, CaseID: "c-" + st.sessionID,
			AgentSlug: "k8sgpt", Status: st.status}).Error; err != nil {
			t.Fatal(err)
		}
	}

	b, err := NewDiagSvc(db, "v").Bundle(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	stats, ok := b["sessions"].(map[string]any)
	if !ok {
		t.Fatalf("sessions 段类型不符: %#v", b["sessions"])
	}
	if e, has := stats["orphan_steps_error"]; has {
		t.Fatalf("滞留环节自检查询失败（诊断面不可谎报零）: %v", e)
	}
	if got, _ := stats["orphan_steps"].(int64); got != 2 {
		t.Fatalf("滞留环节行数应为 2（终态会话挂着的 created + running），实际 %d", got)
	}
}
