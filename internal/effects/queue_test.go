package effects

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/oekit/pkg/timex/clocktest"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// effectDB 内存 SQLite + 只迁移 bq_effect（队列用例不依赖业务表：依赖越少，
// 判据越不会因为业务 schema 变更而假红）。
func effectDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1) // 内存库是「每连接一份」：>1 连接会读到另一份空库
	if err := db.AutoMigrate(&model.Effect{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func onlyRow(t *testing.T, db *gorm.DB) model.Effect {
	t.Helper()
	var rows []model.Effect
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("队列应恰好一行，实得 %d 行", len(rows))
	}
	return rows[0]
}

// makeDue 把行的到期时刻拨回现在（用例要连续制造「可认领」而不必真等退避）。
func makeDue(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Model(&model.Effect{}).Where("1 = 1").
		UpdateColumn("not_before", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
}

func mustRunOnce(t *testing.T, q *Queue, kind string) {
	t.Helper()
	n, err := q.RunOnce(context.Background(), kind, 1)
	if err != nil {
		t.Fatalf("RunOnce(%s): %v", kind, err)
	}
	if n != 1 {
		t.Fatalf("RunOnce(%s) 应认领 1 条，实得 %d", kind, n)
	}
}

func healthOf(t *testing.T, q *Queue, kind string) KindHealth {
	t.Helper()
	for _, h := range q.Health() {
		if h.Kind == kind {
			return h
		}
	}
	t.Fatalf("健康面缺 %s", kind)
	return KindHealth{}
}

// TestEnqueueIsIdempotent 判据 1：同 (kind,key) 重入 ⇒ 一行，attempts 不累加。
func TestEnqueueIsIdempotent(t *testing.T) {
	db := effectDB(t)
	q := New(Options{DB: db})
	if err := q.Register(KindNotice, func(context.Context, Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := q.Enqueue(ctx, KindNotice, "k1", map[string]string{"v": "第一次"}); err != nil {
		t.Fatal(err)
	}
	// 造一个「已经失败过 2 次」的行：重入不该把失败计数清零（重入不是重来）。
	if err := db.Model(&model.Effect{}).Where("1 = 1").
		UpdateColumns(map[string]any{"attempts": 2, "last_error": "上次失败"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(ctx, KindNotice, "k1", map[string]string{"v": "第二次"}); err != nil {
		t.Fatal(err)
	}
	row := onlyRow(t, db)
	if row.Attempts != 2 {
		t.Fatalf("重入不得清零 attempts: got %d", row.Attempts)
	}
	if row.Payload != `{"v":"第二次"}` {
		t.Fatalf("重入必须替换 payload: got %s", row.Payload)
	}
	if time.Since(row.NotBefore) > time.Minute {
		t.Fatalf("重入必须立即到期: not_before=%s", row.NotBefore)
	}
}

// TestEnqueueValidation 未登记 kind / 未注册执行器一律报错：写进库却永远没人执行
// 的行比报错糟得多（它会在诊断面上表现为「积压」而无人知道为什么）。
func TestEnqueueValidation(t *testing.T) {
	db := effectDB(t)
	q := New(Options{DB: db})
	ctx := context.Background()
	if err := q.Enqueue(ctx, "nope", "k", nil); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("未登记 kind 应报 ErrUnknownKind: %v", err)
	}
	if err := q.Enqueue(ctx, KindPush, "k", nil); !errors.Is(err, ErrNoHandler) {
		t.Fatalf("未注册执行器应报 ErrNoHandler: %v", err)
	}
	if err := q.Register(KindPush, nil); !errors.Is(err, ErrNoHandler) {
		t.Fatalf("nil handler 应报 ErrNoHandler: %v", err)
	}
	if err := q.Register("nope", func(context.Context, Effect) error { return nil }); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("未登记 kind 注册应报 ErrUnknownKind: %v", err)
	}
	if err := q.Register(KindPush, func(context.Context, Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := q.Register(KindPush, func(context.Context, Effect) error { return nil }); err == nil {
		t.Fatal("重复注册同一 kind 应报错")
	}
	if err := q.Enqueue(ctx, KindPush, "", nil); err == nil {
		t.Fatal("空 key 应报错（幂等键缺失会让重入变重复入队）")
	}
	if got := q.Health(); len(got) != len(Kinds()) {
		t.Fatalf("健康面必须覆盖每个规格（含未注册的），got %d want %d", len(got), len(Kinds()))
	}
}

func TestRegisterAfterStartRejected(t *testing.T) {
	db := effectDB(t)
	q := New(Options{DB: db, Poll: time.Hour})
	if err := q.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer q.Stop()
	if err := q.Register(KindPush, func(context.Context, Effect) error { return nil }); err == nil {
		t.Fatal("启动后注册执行器必须被拒（静默换掉正在跑的实现是缺陷，不是特性）")
	}
}

// TestSuccessDeletesRow 完成即删行：队列只装「还没做完的事」。
func TestSuccessDeletesRow(t *testing.T) {
	db := effectDB(t)
	q := New(Options{DB: db})
	if err := q.Register(KindPush, func(context.Context, Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindPush, "k", nil); err != nil {
		t.Fatal(err)
	}
	mustRunOnce(t, q, KindPush)
	var n int64
	if err := db.Model(&model.Effect{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("成功后应删行，仍剩 %d 行", n)
	}
	if h := healthOf(t, q, KindPush); h.Delivered != 1 {
		t.Fatalf("健康面 delivered 应为 1: %d", h.Delivered)
	}
}

// TestLaterDoesNotCountAsFailure 判据 3：Later 一万次 ⇒ attempts 仍 0。
//
// 拦的是最贵的那个方向：把背压记成失败 ⇒ 系统最忙时 attempts 飙升 ⇒ 死信与告警
// 同时炸开，而真正做错的事被埋在噪声里。
func TestLaterDoesNotCountAsFailure(t *testing.T) {
	db := effectDB(t)
	q := New(Options{DB: db, Lease: time.Minute})
	if err := q.Register(KindDelivery, func(context.Context, Effect) error {
		return Later(0) // 0 = 仍然到期：让同一行可以被反复认领
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindDelivery, "k", nil); err != nil {
		t.Fatal(err)
	}
	const rounds = 10000
	for i := 0; i < rounds; i++ {
		n, err := q.RunOnce(context.Background(), KindDelivery, 1)
		if err != nil {
			t.Fatalf("第 %d 轮: %v", i, err)
		}
		if n != 1 {
			t.Fatalf("第 %d 轮应认领 1 条（延后必须让它仍可认领），实得 %d", i, n)
		}
	}
	row := onlyRow(t, db)
	if row.Attempts != 0 {
		t.Fatalf("Later %d 次后 attempts 应仍为 0，实得 %d", rounds, row.Attempts)
	}
	if row.LastError != "" {
		t.Fatalf("Later 不得写 last_error（那不是错误），实得 %q", row.LastError)
	}
	h := healthOf(t, q, KindDelivery)
	if h.Deferred != rounds {
		t.Fatalf("deferred 计数: got %d want %d", h.Deferred, rounds)
	}
	if h.ConsecutiveFailures != 0 || h.Alerting {
		t.Fatalf("延后不是失败，不该进失败连击: %+v", h)
	}
}

// TestFailureBacksOff 失败：attempts+1、写 last_error、按退避推后到期时刻。
func TestFailureBacksOff(t *testing.T) {
	db := effectDB(t)
	q := New(Options{DB: db, Lease: time.Minute})
	if err := q.Register(KindPush, func(context.Context, Effect) error { return errPlain }); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindPush, "k", nil); err != nil {
		t.Fatal(err)
	}
	mustRunOnce(t, q, KindPush)
	row := onlyRow(t, db)
	if row.Attempts != 1 {
		t.Fatalf("attempts 应为 1: %d", row.Attempts)
	}
	if row.LastError == "" {
		t.Fatal("失败必须写 last_error")
	}
	// push 的首次退避 = Base = 2s（不是 Min），这里只判「确实被推后了」，
	// 精确值由 TestBackoff 钉死，避免重复口径。
	if !row.NotBefore.After(time.Now().Add(500 * time.Millisecond)) {
		t.Fatalf("失败后必须推后到期时刻，not_before=%s", row.NotBefore)
	}
	// 未到期 => 认领不到（否则退避等于没写）。
	if n, err := q.RunOnce(context.Background(), KindPush, 1); err != nil || n != 0 {
		t.Fatalf("退避期间不该被认领: n=%d err=%v", n, err)
	}
}

// TestDeadLetterKeepsRow writeback 重试上限 3：超限转死信——**留行不删**（删了就
// 等于「悄悄成功」），但永不再到期。
func TestDeadLetterKeepsRow(t *testing.T) {
	db := effectDB(t)
	var alerts []Alert
	q := New(Options{DB: db, Lease: time.Minute, OnAlert: func(a Alert) { alerts = append(alerts, a) }})
	if err := q.Register(KindWriteback, func(context.Context, Effect) error { return errPlain }); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindWriteback, "k", nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		makeDue(t, db)
		mustRunOnce(t, q, KindWriteback)
	}
	row := onlyRow(t, db)
	if row.Attempts != 3 {
		t.Fatalf("attempts 应为 3（writeback 上限）: %d", row.Attempts)
	}
	if row.NotBefore.Year() != 9999 {
		t.Fatalf("死信的 not_before 应推到哨兵时刻，实得 %s", row.NotBefore)
	}
	if n, err := q.RunOnce(context.Background(), KindWriteback, 1); err != nil || n != 0 {
		t.Fatalf("死信永不再到期: n=%d err=%v", n, err)
	}
	if len(alerts) != 1 || alerts[0].Reason != AlertDeadLetter {
		t.Fatalf("转死信应告警一次（reason=%s）: %+v", AlertDeadLetter, alerts)
	}
	if alerts[0].Key != "k" {
		t.Fatalf("死信告警必须带出效果键: %+v", alerts[0])
	}
	if h := healthOf(t, q, KindWriteback); h.Parked != 1 {
		t.Fatalf("健康面 parked 应为 1: %d", h.Parked)
	}
}

// TestAlertOnlyAfterThreshold 单次抖动不告警：连续 3 次才告警，且只告警一次。
func TestAlertOnlyAfterThreshold(t *testing.T) {
	db := effectDB(t)
	var alerts []Alert
	q := New(Options{DB: db, Lease: time.Minute, OnAlert: func(a Alert) { alerts = append(alerts, a) }})
	if err := q.Register(KindNotice, func(context.Context, Effect) error { return errPlain }); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindNotice, "k", nil); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		makeDue(t, db)
		mustRunOnce(t, q, KindNotice)
		if len(alerts) != 0 {
			t.Fatalf("第 %d 次失败不该告警（阈值 %d）: %+v", i, DefaultAlertAfter, alerts)
		}
	}
	makeDue(t, db)
	mustRunOnce(t, q, KindNotice)
	if len(alerts) != 1 {
		t.Fatalf("连续 %d 次失败应告警一次: %+v", DefaultAlertAfter, alerts)
	}
	if alerts[0].Reason != AlertConsecutiveFailures || alerts[0].Failures != DefaultAlertAfter {
		t.Fatalf("告警内容不符: %+v", alerts[0])
	}
	// 键必须带出来：没有它只知道「notice 坏了」，不知道坏的是哪一条。
	if alerts[0].Key != "k" {
		t.Fatalf("告警必须带出效果键（定位到具体那条）: %+v", alerts[0])
	}
	makeDue(t, db)
	mustRunOnce(t, q, KindNotice)
	if len(alerts) != 1 {
		t.Fatalf("同一次连击只告警一次（不刷屏）: %+v", alerts)
	}
	if h := healthOf(t, q, KindNotice); !h.Alerting || h.ConsecutiveFailures != 4 {
		t.Fatalf("健康面应处于告警态且连击=4: %+v", h)
	}
}

// TestSuccessResetsFailureStreak 一次成功即清零连击：健康是「最近状态」，不是历史。
func TestSuccessResetsFailureStreak(t *testing.T) {
	db := effectDB(t)
	fail := true
	q := New(Options{DB: db, Lease: time.Minute})
	if err := q.Register(KindPush, func(context.Context, Effect) error {
		if fail {
			return errPlain
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := q.Enqueue(ctx, KindPush, "k", nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		makeDue(t, db)
		mustRunOnce(t, q, KindPush)
	}
	if h := healthOf(t, q, KindPush); h.ConsecutiveFailures != 2 {
		t.Fatalf("连击应为 2: %+v", h)
	}
	fail = false
	makeDue(t, db)
	mustRunOnce(t, q, KindPush)
	h := healthOf(t, q, KindPush)
	if h.ConsecutiveFailures != 0 || h.Alerting {
		t.Fatalf("成功后连击必须清零: %+v", h)
	}
	if h.LastSuccessAt.IsZero() {
		t.Fatal("成功后应记 last_success_at")
	}
}

// TestBlockedNoticeDoesNotBlockPush 判据 2：一个 notice 卡住 ⇒ 只挡 notice，push 照跑。
//
// 批732 改 clocktest.FakeClock 驱动：原版 Poll=5ms 真 ticker + 5ms 轮询 + 5s 封顶
// （估时窗形态——负载下靠 5s 余量兜底）；现在 BlockUntil 等全部 worker 挂上 ticker
// 后 Advance 一格=全体同时到点，后续等待全是通道事件（claimed/pushed），零轮询。
func TestBlockedNoticeDoesNotBlockPush(t *testing.T) {
	db := effectDB(t)
	clk := clocktest.NewFakeClock(time.Now())
	const poll = time.Second // 任意值：到点由 Advance 决定，与真实时长无关
	var mu sync.Mutex
	pushed := 0
	pushedCh := make(chan struct{}, 1)
	block := make(chan struct{})
	claimed := make(chan struct{}, 1)
	q := New(Options{DB: db, Lease: time.Minute, Poll: poll, Clock: clk})
	if err := q.Register(KindNotice, func(ctx context.Context, e Effect) error {
		select {
		case claimed <- struct{}{}:
		default:
		}
		<-block // 卡住一个 notice worker（notice 是 concurrency=1 的保序类）
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.Register(KindPush, func(context.Context, Effect) error {
		mu.Lock()
		pushed++
		mu.Unlock()
		select {
		case pushedCh <- struct{}{}:
		default:
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := q.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); q.Stop() })
	// worker 数 = Σ concurrency：notice×1 + push×4 ⇒ 5 只 ticker 全部挂上再推进
	// （先 Advance 后挂上 = 该 worker 本轮不触发，用例假败）。
	clk.BlockUntil(1 + 4)

	if err := q.Enqueue(ctx, KindNotice, "n1", nil); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(ctx, KindPush, "p1", nil); err != nil {
		t.Fatal(err)
	}
	clk.Advance(poll)
	// 先等 notice 真的被卡住，否则这条用例可能「在 notice 还没被认领时就通过」。
	select {
	case <-claimed:
	case <-time.After(5 * time.Second):
		t.Fatal("notice 未被认领（用例没进入被卡住的状态）")
	}
	select {
	case <-pushedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("notice 卡住时 push 也被挡住了（判据 2 失效）")
	}
	mu.Lock()
	got := pushed
	mu.Unlock()
	if got != 1 {
		t.Fatalf("push 应恰好处理 1 条，实际 %d", got)
	}
	close(block)
}

// TestSafeCallPreservesPanicIdentity handler `panic(err)` 抛出的错误类型经收编后
// **身份仍在**（oekit/pkg/errors.Recovered + %w，批次五百七十）：旧写法 `%v` 把
// panic 值拍成纯文本，IsLater/errors.Is 这类判定在 panic 路径上当场失明。
//
// 变异判据：把 safeCall 里的 `%w` 改回 `%v`（或去掉 Recovered），本用例必须变红。
func TestSafeCallPreservesPanicIdentity(t *testing.T) {
	sentinel := errors.New("typed-boom")
	err := safeCall(context.Background(), func(context.Context, Effect) error {
		panic(sentinel)
	}, Effect{})
	if !errors.Is(err, sentinel) {
		t.Fatalf("panic 抛出的错误身份应保留（errors.Is 可判），got %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "handler panic") {
		t.Fatalf("panic 收编文本应保留既有前缀，got %v", err)
	}
}

// TestHandlerPanicIsContained 一条 handler 的 panic 不许打死整个队列。
func TestHandlerPanicIsContained(t *testing.T) {
	db := effectDB(t)
	q := New(Options{DB: db, Lease: time.Minute})
	if err := q.Register(KindPush, func(context.Context, Effect) error { panic("boom") }); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindPush, "k", nil); err != nil {
		t.Fatal(err)
	}
	mustRunOnce(t, q, KindPush)
	row := onlyRow(t, db)
	if row.Attempts != 1 {
		t.Fatalf("panic 应记一次失败: attempts=%d", row.Attempts)
	}
	if row.LastError == "" {
		t.Fatal("panic 必须留痕（last_error）")
	}
}

// TestEnqueueFromNilQueue 未装配队列时 Enqueue 报错（调用方据此回落），不 panic。
func TestEnqueueFromNilQueue(t *testing.T) {
	var q *Queue
	if err := q.Enqueue(context.Background(), KindPush, "k", nil); err == nil {
		t.Fatal("nil 队列入队应报错")
	}
	if h := q.Health(); h != nil {
		t.Fatalf("nil 队列健康面应为 nil: %+v", h)
	}
	if _, err := q.RunOnce(context.Background(), KindPush, 1); err == nil {
		t.Fatal("nil 队列 RunOnce 应报错")
	}
	q.Stop() // 未启动时可重复调用
}
