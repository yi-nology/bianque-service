package finalize

// 终态事件 Outbox 的**收尾面集成**判据（kernel `reconcile.FinalizeStore` #272 收编，批 596）：
//
//   - 终态写入与终态事件同一事务（断言「Outbox 行随 FinalizeTaskError 落库」）；
//   - 现场投递失败 ⇒ 行保留（终态已落、事件不丢），恢复式补做后送达 bq_event；
//   - 事件载荷经 RedactPayload 脱敏后入库（载荷面纪律与 bq_event 同源）。
//
// 反向验证（AtomicSameTx 的表级反向在 repo 层已钉；这里钉收尾面的降级路径）：
// 现场投递失败不得把收尾主链打红（flushFinalizeOutbox 吞错只留痕）。

import (
	"context"
	"errors"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/publish"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// outboxFailPub 带故障开关的投递桩：fail=true 时 PubErr 返回错误（模拟落库失败）。
// 恢复侧 PubErr 模拟「管线落库成功」（写一条 bq_event）——补做的可观测终点就是它。
type outboxFailPub struct {
	contract.Publisher
	db   *gorm.DB
	mu   sync.Mutex
	fail bool
}

func (p *outboxFailPub) PubErr(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail {
		return errors.New("db down")
	}
	return repo.InsertEvent(context.Background(), p.db, &model.Event{
		SessionID: sessionID, CaseID: caseID, Type: typ, Level: level,
		Payload: repo.MustPayload(payload), CreatedAt: time.Now(),
	})
}

func TestFinalizeTaskErrorOutboxSurvivesPublishFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	pub := &outboxFailPub{db: db, fail: true}
	core := &fakeCore{comp: &fakeCompactor{}, queue: &fakeQueue{}, verif: &fakeVerifier{}, pub: pub}
	f := New(core)

	status, _ := f.FinalizeTaskError(context.Background(), db, sess, errors.New("boom"))
	if status != model.SessionFailed {
		t.Fatalf("收尾应落 failed: status=%q", status)
	}
	// 终态已落 + Outbox 行保留（现场投递失败 ⇒ 待补做）。
	var pending int64
	db.Model(&model.FinalizeOutbox{}).Where("delivered = ?", false).Count(&pending)
	if pending != 1 {
		t.Fatalf("现场投递失败时 Outbox 行必须保留待补做，实际 pending=%d", pending)
	}
	var evN int64
	db.Model(&model.Event{}).Where("type = ?", eventbus.EventSessionFinished).Count(&evN)
	if evN != 0 {
		t.Fatalf("投递失败时 bq_event 不得有该事件，实际 %d", evN)
	}

	// 恢复：恢复循环同款补做（publish.DeliverFinalizeOutbox）⇒ 送达 bq_event 并标记。
	pub.mu.Lock()
	pub.fail = false
	pub.mu.Unlock()
	n, derr := publish.DeliverFinalizeOutbox(context.Background(), db, core.pub)
	if derr != nil || n != 1 {
		t.Fatalf("补做应送达 1 条: n=%d err=%v", n, derr)
	}
	db.Model(&model.FinalizeOutbox{}).Where("delivered = ?", false).Count(&pending)
	if pending != 0 {
		t.Fatalf("补做后应无未投递行，实际 %d", pending)
	}
	db.Model(&model.Event{}).Where("type = ?", eventbus.EventSessionFinished).Count(&evN)
	if evN != 1 {
		t.Fatalf("补做必须经 Pub 管线落 bq_event，实际 %d 条", evN)
	}
}
