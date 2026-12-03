package publish

// 终态事件 Outbox 投递面的判据（kernel #272，批 596）：
//
//   - 投递走 PubErr（落库失败 ⇒ 错误上抛 ⇒ 行保留），普通发布面（Pub，fire-and-forget）
//     不得用于判「已投递」；
//   - 投递 = 同一条 Pub 管线（脱敏 → bq_event 落库 → 广播）：重投幂等；
//   - pub 不实现 PubErr（测试桩）⇒ 显式降级为 fire-and-forget 并标记已投递——
//     「降级必须可见」：降级形态下「已投递」只按调用成功推定，测试钉住这个语义。
//
// 反向验证：投递失败（PubErr 返回错误）⇒ 行保留、不越行投递。

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// outboxFakePub 投递面测试桩：记录投递调用，按需失败；实现 PubErr（可判失败）。
type outboxFakePub struct {
	contract.Publisher
	calls   []string
	failIDs map[string]error
}

func (p *outboxFakePub) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	p.calls = append(p.calls, sessionID+"/"+typ)
}

func (p *outboxFakePub) PubErr(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) error {
	p.calls = append(p.calls, sessionID+"/"+typ)
	if err, ok := p.failIDs[sessionID]; ok {
		return err
	}
	return nil
}

// DegradedPub 只有 Pub 的桩：钉「无 PubErr ⇒ 显式降级」语义。
type DegradedPub struct {
	contract.Publisher
	calls []string
}

func (p *DegradedPub) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	p.calls = append(p.calls, sessionID+"/"+typ)
}

// callsOf 记录 helper（DegradedPub 的字段经 embed 接口不可见，这里统一读）。
func callsOf(p contract.Publisher) []string {
	switch t := p.(type) {
	case *outboxFakePub:
		return t.calls
	case *DegradedPub:
		return t.calls
	}
	return nil
}

func newOutboxSession(t *testing.T, db *gorm.DB, id string, status string) {
	t.Helper()
	if err := db.Create(&model.Session{SessionID: id, CaseID: "c1", Status: status}).Error; err != nil {
		t.Fatal(err)
	}
}

func newOutboxRow(t *testing.T, db *gorm.DB, id, status string) model.FinalizeOutbox {
	t.Helper()
	ev := model.FinalizeOutbox{
		EventID:   "finalize:" + id + ":failed",
		SessionID: id,
		CaseID:    "c1",
		Type:      "session_finished",
		Level:     "error",
		Payload:   []byte(`{"error":"boom"}`),
	}
	if status != "" {
		_ = status
	}
	if err := db.Create(&ev).Error; err != nil {
		t.Fatal(err)
	}
	return ev
}

// TestDeliverFinalizeOutboxConfirmedDelivery PubErr 桩：投递成功 ⇒ 行标记已投递；
// 投递失败 ⇒ 行保留、不越行投递（保序）。
func TestDeliverFinalizeOutboxConfirmedDelivery(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	newOutboxSession(t, db, "s1", model.SessionFailed)
	newOutboxSession(t, db, "s2", model.SessionFailed)
	newOutboxRow(t, db, "s1", "")
	newOutboxRow(t, db, "s2", "")

	pub := &outboxFakePub{failIDs: map[string]error{"s1": errors.New("db down")}}
	if _, err := DeliverFinalizeOutbox(ctx, db, pub); err == nil {
		t.Fatal("投递失败必须把错误带回来")
	}
	if got := callsOf(pub); len(got) != 1 {
		t.Fatalf("失败必须停在失败行（保序），实际投递 %v", got)
	}
	// 行保留。
	var pending int64
	db.Model(&model.FinalizeOutbox{}).Where("delivered = ?", false).Count(&pending)
	if pending != 2 {
		t.Fatalf("失败行必须保留，实际未投递 %d", pending)
	}

	// 恢复：解除故障桩后整批投递成功并标记。
	pub.failIDs = nil
	if n, err := DeliverFinalizeOutbox(ctx, db, pub); err != nil || n != 2 {
		t.Fatalf("恢复后应投递 2 条: n=%d err=%v", n, err)
	}
	db.Model(&model.FinalizeOutbox{}).Where("delivered = ?", false).Count(&pending)
	if pending != 0 {
		t.Fatalf("投递成功应全部标记，实际未投递 %d", pending)
	}
}

// TestDeliverFinalizeOutboxDegraded 无 PubErr 的桩 ⇒ 显式降级：调用即视为已投递
// （行标记），钉住「降级可见」的语义边界。
func TestDeliverFinalizeOutboxDegraded(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	newOutboxSession(t, db, "s1", model.SessionFailed)
	newOutboxRow(t, db, "s1", "")

	pub := &DegradedPub{}
	if n, err := DeliverFinalizeOutbox(ctx, db, pub); err != nil || n != 1 {
		t.Fatalf("降级形态应投递 1 条: n=%d err=%v", n, err)
	}
	var delivered int64
	db.Model(&model.FinalizeOutbox{}).Where("delivered = ?", true).Count(&delivered)
	if delivered != 1 {
		t.Fatalf("降级形态按调用成功推定已投递，实际 %d", delivered)
	}
}
