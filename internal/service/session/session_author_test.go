package session

// 用户输入作者留痕（LoopForge 参与者/消息作者对齐）：人类登录身份落
// user_input.payload.author；机器/匿名/评测不落（不外发匿名 uuid）。

import (
	"context"
	"testing"
	"time"

	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func nextUserInput(t *testing.T, sub <-chan eventbus.Event) map[string]any {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == eventbus.EventUserInput {
				return ev.Payload
			}
		case <-deadline:
			t.Fatal("超时未收到 user_input 事件")
		}
	}
}

func TestPublishUserInputAuthor(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatalf("migrate event: %v", err)
	}
	bus := eventbus.New()
	sub, cancel := bus.Subscribe(context.Background())
	defer cancel()
	svc := NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: bus}), nil)
	ctx := context.Background()

	// 人类创建：author=登录身份。
	sess, err := svc.Create(ctx, "incident", "排查磁盘", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	p := nextUserInput(t, sub)
	if p["author"] != "alice" || p["text"] != "排查磁盘" {
		t.Fatalf("人类创建应落 author=alice: %v", p)
	}

	// 机器创建：不落 author（来源徽标由 creator 前缀表达）。
	if _, err := svc.Create(ctx, "incident", "告警巡检", "h1", "", "", "", "", model.CreatorAutomation+"auto-1", vAdmin); err != nil {
		t.Fatalf("建机器会话: %v", err)
	}
	if p = nextUserInput(t, sub); p["author"] != nil {
		t.Fatalf("机器创建不应落 author: %v", p)
	}

	// 匿名创建：不外发匿名 uuid。
	if _, err := svc.Create(ctx, "incident", "匿名提问", "h1", "", "", "", "", vAnon.Identity, vAnon); err != nil {
		t.Fatalf("建匿名单会话: %v", err)
	}
	if p = nextUserInput(t, sub); p["author"] != nil {
		t.Fatalf("匿名创建不应落 author: %v", p)
	}

	// 运行中人类注入（排队）：author=bob + queued=true。
	if err := db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).Update("status", model.SessionRunning).Error; err != nil {
		t.Fatalf("置 running: %v", err)
	}
	if _, _, err := svc.InjectInput(ctx, sess.SessionID, "排队消息", false, vBob); err != nil {
		t.Fatalf("注入排队: %v", err)
	}
	p = nextUserInput(t, sub)
	if p["author"] != "bob" || p["queued"] != true || p["text"] != "排队消息" {
		t.Fatalf("人类注入应落 author=bob 且 queued: %v", p)
	}

	// 匿名注入：仍不落 author。
	if _, _, err := svc.InjectInput(ctx, sess.SessionID, "匿名排队", false, vAnon); err != nil {
		t.Fatalf("匿名注入: %v", err)
	}
	if p = nextUserInput(t, sub); p["author"] != nil {
		t.Fatalf("匿名注入不应落 author: %v", p)
	}

	// 队列提升（QueuePromote）：沿用原排队条目的作者（谁点「引导」不改变原发言人）。
	var queued model.SessionInput
	if err := db.Where("session_id = ? AND content = ? AND status = ?", sess.SessionID, "排队消息", "admitted").
		First(&queued).Error; err != nil {
		t.Fatalf("查排队条目: %v", err)
	}
	if queued.Author != "bob" {
		t.Fatalf("排队条目应持久化作者 bob: %+v", queued)
	}
	if _, _, err := svc.QueuePromote(ctx, sess.SessionID, queued.ID); err != nil {
		t.Fatalf("QueuePromote: %v", err)
	}
	p = nextUserInput(t, sub)
	if p["author"] != "bob" || p["text"] != "排队消息" || p["takeover"] != true {
		t.Fatalf("提升事件应沿用原作者 bob 且 takeover: %v", p)
	}
}
