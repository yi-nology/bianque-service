package common

// 通知器 × 统一副作用队列的接线用例（方案 §4.2，批次五百二十八）。
//
// 这层钉的是**接线**：终态卡是否真的先落库、队列是否真的把卡送出去、队列挂掉
// 是否真的回落。队列自身的调度语义在 internal/effects 里测，不在这里重复。

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/effects"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func effectFixture(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Effect{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// captureServer 记录收到的 POST 体并可控返回码。
func captureServer(t *testing.T, status int) (*httptest.Server, *[]byte, *int32) {
	t.Helper()
	var body []byte
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = b
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &body, &hits
}

func queueRows(t *testing.T, db *gorm.DB) []model.Effect {
	t.Helper()
	var rows []model.Effect
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("等待超时: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestSessionFinishedGoesThroughQueue 终态卡先落库、再由队列送出：
// 「落库了但还没发」与「发出去了」必须能被分开观测。
func TestSessionFinishedGoesThroughQueue(t *testing.T) {
	db := effectFixture(t)
	srv, body, hits := captureServer(t, http.StatusOK)
	n := NewNotifier(srv.URL, "raw", "https://console.example")
	n.SkipOutboundGuard = true
	q := effects.New(effects.Options{DB: db, Lease: time.Minute})
	if err := q.Register(effects.KindPush, n.PushHandler()); err != nil {
		t.Fatal(err)
	}
	n.SetEffectQueue(q)

	n.SessionFinished("s1", "磁盘告警", "im", model.SessionSucceeded, "已定位", false)

	rows := queueRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("终态卡应落一条队列行，实得 %d", len(rows))
	}
	if rows[0].Kind != effects.KindPush {
		t.Fatalf("kind 应为 %s: %s", effects.KindPush, rows[0].Kind)
	}
	if rows[0].Key != "session:s1:final" {
		t.Fatalf("幂等键不符: %s", rows[0].Key)
	}
	if atomic.LoadInt32(hits) != 0 {
		t.Fatal("入队阶段不该已经发出（那就不叫「先落库再执行」了）")
	}

	if n, err := q.RunOnce(context.Background(), effects.KindPush, 1); err != nil || n != 1 {
		t.Fatalf("队列执行: n=%d err=%v", n, err)
	}
	if got := atomic.LoadInt32(hits); got != 1 {
		t.Fatalf("队列应把卡送出去一次，实得 %d", got)
	}
	if !strings.Contains(string(*body), "磁盘告警") {
		t.Fatalf("推送体应含卡片正文: %s", string(*body))
	}
	if left := queueRows(t, db); len(left) != 0 {
		t.Fatalf("送达后应删行，仍剩 %d", len(left))
	}
}

// TestSessionFinishedReentryReplacesCard 同一会话重入 ⇒ 一行（终态卡只该有一张）。
func TestSessionFinishedReentryReplacesCard(t *testing.T) {
	db := effectFixture(t)
	srv, _, _ := captureServer(t, http.StatusOK)
	n := NewNotifier(srv.URL, "raw", "")
	n.SkipOutboundGuard = true
	q := effects.New(effects.Options{DB: db})
	if err := q.Register(effects.KindPush, n.PushHandler()); err != nil {
		t.Fatal(err)
	}
	n.SetEffectQueue(q)

	n.SessionFinished("s1", "磁盘告警", "im", model.SessionFailed, "失败", false)
	n.SessionFinished("s1", "磁盘告警", "im", model.SessionSucceeded, "复核后通过", true)

	rows := queueRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("同一会话重入必须仍是一行，实得 %d", len(rows))
	}
	if !strings.Contains(rows[0].Payload, "待人工复核") {
		t.Fatalf("重入必须替换为最新卡片内容: %s", rows[0].Payload)
	}
}

// TestSessionFinishedFallsBackWithoutHandler 队列不可用（未注册执行器）时回落直接
// 推送：队列是新增的可靠面，它挂了不该让原本能送达的卡跟着丢。
func TestSessionFinishedFallsBackWithoutHandler(t *testing.T) {
	db := effectFixture(t)
	srv, _, hits := captureServer(t, http.StatusOK)
	n := NewNotifier(srv.URL, "raw", "")
	n.SkipOutboundGuard = true
	q := effects.New(effects.Options{DB: db}) // 刻意不注册 push 执行器
	n.SetEffectQueue(q)

	n.SessionFinished("s1", "磁盘告警", "im", model.SessionSucceeded, "已定位", false)

	if rows := queueRows(t, db); len(rows) != 0 {
		t.Fatalf("执行器缺失时不该落行（落下去也没人执行）: %d", len(rows))
	}
	waitFor(t, "回落直接推送", func() bool { return atomic.LoadInt32(hits) == 1 })
}

// TestPushHandlerFailureKeepsRow 非 2xx 是失败：行必须留下（下轮重试），不许当成送达。
func TestPushHandlerFailureKeepsRow(t *testing.T) {
	db := effectFixture(t)
	srv, _, _ := captureServer(t, http.StatusInternalServerError)
	n := NewNotifier(srv.URL, "raw", "")
	n.SkipOutboundGuard = true
	q := effects.New(effects.Options{DB: db, Lease: time.Minute})
	if err := q.Register(effects.KindPush, n.PushHandler()); err != nil {
		t.Fatal(err)
	}
	n.SetEffectQueue(q)

	if err := n.Deliver("正文", "正文"); err == nil {
		t.Fatal("非 2xx 必须返回错误")
	}
	n.SessionFinished("s1", "磁盘告警", "im", model.SessionSucceeded, "已定位", false)
	if n, err := q.RunOnce(context.Background(), effects.KindPush, 1); err != nil || n != 1 {
		t.Fatalf("队列执行: n=%d err=%v", n, err)
	}
	rows := queueRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("非 2xx 必须留行重试，实得 %d 行", len(rows))
	}
	if rows[0].Attempts != 1 || rows[0].LastError == "" {
		t.Fatalf("失败应记 attempts/last_error: %+v", rows[0])
	}
}

// TestPushHandlerRejectsCorruptPayload 载荷坏了不是「暂时不能做」：如实报错，
// 交给退避/死信机制，并在 last_error 里留下原因。
func TestPushHandlerRejectsCorruptPayload(t *testing.T) {
	db := effectFixture(t)
	srv, _, _ := captureServer(t, http.StatusOK)
	n := NewNotifier(srv.URL, "raw", "")
	n.SkipOutboundGuard = true
	q := effects.New(effects.Options{DB: db, Lease: time.Minute})
	if err := q.Register(effects.KindPush, n.PushHandler()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := repo.EnqueueEffect(ctx, db, effects.KindPush, "corrupt", "{不是 JSON"); err != nil {
		t.Fatal(err)
	}
	if n, err := q.RunOnce(ctx, effects.KindPush, 1); err != nil || n != 1 {
		t.Fatalf("队列执行: n=%d err=%v", n, err)
	}
	rows := queueRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("坏载荷必须留行（走退避/死信），实得 %d 行", len(rows))
	}
	if !strings.Contains(rows[0].LastError, "载荷") {
		t.Fatalf("last_error 应说明载荷问题: %q", rows[0].LastError)
	}
	// 空正文同理：渲染不出卡片 = 做不成，不能当成「送达」。
	if err := db.Model(&model.Effect{}).Where("key = ?", "corrupt").
		UpdateColumns(map[string]any{"payload": `{"markdown":"","text":""}`, "attempts": 0, "last_error": "",
			"not_before": time.Now().Add(-time.Second)}).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := q.RunOnce(ctx, effects.KindPush, 1); err != nil || n != 1 {
		t.Fatalf("队列执行: n=%d err=%v", n, err)
	}
	if rows := queueRows(t, db); len(rows) != 1 || !strings.Contains(rows[0].LastError, "为空") {
		t.Fatalf("空正文应留行并写明原因: %+v", rows)
	}
}

// 入队失败且回落直推也失败时必须返回错误（批次五百三十二）：调用方据此不落「已通知」
// 标记。此前 SessionFinished 无返回值，调用方只能无条件标记——抖动窗口内这张卡被永久放弃。
func TestSessionFinishedReportsDeliveryFailure(t *testing.T) {
	db := effectFixture(t)
	q := effects.New(effects.Options{DB: db, Lease: time.Minute})
	// 入队失败：把队列表拿掉（模拟底座不可用）。必须在 New 之后——它自带迁移。
	if err := db.Migrator().DropTable(&model.Effect{}); err != nil {
		t.Fatal(err)
	}
	bad, _, _ := captureServer(t, http.StatusInternalServerError)
	n := NewNotifier(bad.URL, "raw", "")
	n.SkipOutboundGuard = true
	n.SetEffectQueue(q)
	if err := n.SessionFinished("s1", "磁盘告警", "im", model.SessionFailed, "失败", false); err == nil {
		t.Fatal("入队失败且回落 500：必须返回错误（否则调用方会把卡标成已通知）")
	}

	// 对照：回落路走通时应返回 nil（同一判定面，不是恒错）
	ok, _, _ := captureServer(t, http.StatusOK)
	n2 := NewNotifier(ok.URL, "raw", "")
	n2.SkipOutboundGuard = true
	n2.SetEffectQueue(effects.New(effects.Options{DB: db, Lease: time.Minute}))
	if err := n2.SessionFinished("s2", "磁盘告警", "im", model.SessionFailed, "失败", false); err != nil {
		t.Fatalf("回落送达成功不应报错: %v", err)
	}
}
