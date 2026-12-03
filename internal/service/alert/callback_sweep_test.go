package alert

// 告警回推扫描的两条硬约束（批次五百三十三）：①一轮必须有墙钟预算（逐行同步 POST，
// 50 行 × 8s 会把 1min 周期整个吃掉）；②预算用尽后下一轮要从停下的位置继续——
// 否则「总排在最前的坏行」会永久饿死后面的行。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// cbSink 回推接收端：记录每次尝试的 fingerprint（含失败），可注入延迟与状态码。
type cbSink struct {
	mu     sync.Mutex
	seen   []string
	delay  time.Duration
	status int
}

func (c *cbSink) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Fingerprint string `json:"fingerprint"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &p)
		c.mu.Lock()
		c.seen = append(c.seen, p.Fingerprint)
		delay, status := c.delay, c.status
		c.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (c *cbSink) fps() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.seen...)
}

func cbFixture(t *testing.T) (*AlertSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Alert{}, &model.Session{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	svc := NewAlertSvc(db, nil, nil, "tok", 0, 0)
	svc.SkipOutboundGuard = true // 回环夹具（生产恒过出站守卫）
	svc.callbackClient = &http.Client{Timeout: 2 * time.Second}
	return svc, db
}

func seedCB(t *testing.T, db *gorm.DB, fp, url string) {
	t.Helper()
	sess := &model.Session{SessionID: "sess-" + fp, Status: model.SessionFailed, Host: "h"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	a := model.Alert{Source: "test", Fingerprint: fp, StartsAt: "2026-11-08T00:00:00Z",
		Status: "firing", SessionID: sess.SessionID, Title: "告警 " + fp, CallbackURL: url}
	if err := db.Create(&a).Error; err != nil {
		t.Fatal(err)
	}
}

// 预算用尽即让出本轮：不许把「没试过」当成「处理完」。
func TestSweepCallbacksBudgetYieldsRound(t *testing.T) {
	sink := &cbSink{delay: 50 * time.Millisecond, status: http.StatusOK}
	srv := sink.server(t)
	svc, db := cbFixture(t)
	for _, fp := range []string{"fp1", "fp2", "fp3", "fp4", "fp5"} {
		seedCB(t, db, fp, srv.URL)
	}
	svc.callbackSweep = common.NewScanRotation(60 * time.Millisecond)

	svc.SweepCallbacks(context.Background())

	got := sink.fps()
	if len(got) == 0 || len(got) >= 5 {
		t.Fatalf("预算应让出本轮（尝试数应在 1..4），实际 %d: %v", len(got), got)
	}
	var left int64
	if err := db.Model(&model.Alert{}).Where("notified_at IS NULL").Count(&left).Error; err != nil {
		t.Fatal(err)
	}
	if left == 0 {
		t.Fatal("预算用尽后不可能所有行都已标记——那说明「没试过」被记成了「处理完」")
	}
	// 游标前移的判据落在 Begin 的下一轮起点上（上游 ScanRotation 不暴露 Cursor；
	// 起点 != 0 即「下轮不再从第 1 行重来」）。
	if start, _ := svc.callbackSweep.Begin(5, 0); start == 0 {
		t.Fatal("预算用尽后起点应前移（否则总排在最前的坏行会永久饿死后面）")
	}
}

// 第二轮从停下的位置继续转：起点不同，且最终不遗漏。
//
// 判据必须落在「起点」这个量上，而不能落在「本轮试过哪些行」上：若夹具让首轮那几行
// 因 2xx 被标记，则第二轮 pending 集合已经缩水，此时「恒从 0 开始」与「从游标接着转」
// 都会取到与首轮不同的行——断言照样绿（批次五百三十三 M2 变异体即因此存活）。
// 故此处让回推**恒失败**（5xx，行保持未标记 ⇒ pending 集合跨轮不变），判据改为
// 「第二轮首个 fingerprint 不得在首轮出现过」（与返回顺序无关）。
func TestSweepCallbacksRotatesStart(t *testing.T) {
	sink := &cbSink{delay: 50 * time.Millisecond, status: http.StatusInternalServerError}
	srv := sink.server(t)
	svc, db := cbFixture(t)
	for _, fp := range []string{"fp1", "fp2", "fp3", "fp4", "fp5"} {
		seedCB(t, db, fp, srv.URL)
	}
	svc.callbackSweep = common.NewScanRotation(60 * time.Millisecond)

	svc.SweepCallbacks(context.Background())
	first := sink.fps()
	if len(first) == 0 || len(first) >= 5 {
		t.Fatalf("首轮应只试一部分，实际 %d", len(first))
	}
	svc.SweepCallbacks(context.Background())
	second := sink.fps()[len(first):]
	if len(second) == 0 {
		t.Fatal("第二轮应继续尝试，实际 0 次")
	}
	for _, fp := range first {
		if second[0] == fp {
			start, _ := svc.callbackSweep.Begin(5, 0)
			t.Fatalf("第二轮应从停下的位置继续（下一起点 %d），实际重试了首轮已试过的 %s（首轮 %v）", start, fp, first)
		}
	}

	// 轮转的终局：多轮之后必须把所有行都覆盖到（否则「总排在最前的坏行」会饿死后面）。
	seen := map[string]bool{}
	for _, fp := range sink.fps() {
		seen[fp] = true
	}
	for round := 0; round < 10 && len(seen) < 5; round++ {
		svc.SweepCallbacks(context.Background())
		seen = map[string]bool{}
		for _, fp := range sink.fps() {
			seen[fp] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("轮转应在若干轮内覆盖全部 5 行，实际只覆盖 %d: %v", len(seen), seen)
	}
}

// 正常路径不回归：预算充足时全部送达并落标记，重复扫描不再推。
func TestSweepCallbacksDeliversAll(t *testing.T) {
	sink := &cbSink{status: http.StatusOK}
	srv := sink.server(t)
	svc, db := cbFixture(t)
	for _, fp := range []string{"fp1", "fp2", "fp3"} {
		seedCB(t, db, fp, srv.URL)
	}

	svc.SweepCallbacks(context.Background())
	if n := len(sink.fps()); n != 3 {
		t.Fatalf("应变 3 次尝试，实际 %d", n)
	}
	var marked int64
	if err := db.Model(&model.Alert{}).Where("notified_at IS NOT NULL").Count(&marked).Error; err != nil {
		t.Fatal(err)
	}
	if marked != 3 {
		t.Fatalf("2xx 应全部落标记，实际 %d", marked)
	}
	svc.SweepCallbacks(context.Background())
	if n := len(sink.fps()); n != 3 {
		t.Fatalf("已标记行不得重推，实际总尝试 %d", n)
	}
}

// 预算常量本身也要有判据（同 TestOutcomeSweepBudgetWithinPeriod）：0 ⇒ 每轮立刻过期、
// 一条也不处理；≥ 周期 ⇒ 等于没设。周期源：background.go 的 alert-callback-sweep = 1min。
func TestCallbackSweepBudgetWithinPeriod(t *testing.T) {
	if callbackSweepBudget <= 0 || callbackSweepBudget >= time.Minute {
		t.Fatalf("回推预算必须在 (0, 1min) 内（周期 1min），got %v", callbackSweepBudget)
	}
}

// ===== 批次五百三十九：会话已不存在的告警行不得永久占 pending 集合 =====

// injectSessionReadFailure 只让「读会话行」的查询报错（模拟 DB 抖动/超时）。
// 按 Dest 类型判而非表名：Before("gorm:query") 阶段 Statement.Table 可能还没定，
// 按它判会静默不命中（用例假绿）。approval 包有同款夹具，两处各自独立。
func injectSessionReadFailure(t *testing.T, db *gorm.DB) {
	t.Helper()
	want := reflect.TypeOf(&model.Session{})
	if err := db.Callback().Query().Before("gorm:query").Register("inject:session_read_fail", func(d *gorm.DB) {
		if d.Statement != nil && reflect.TypeOf(d.Statement.Dest) == want {
			d.AddError(errors.New("注入的会话读故障"))
		}
	}); err != nil {
		t.Fatal(err)
	}
}

// 会话行已不存在：回推载荷全部来自会话终态，这条回推永远无法完成 ⇒ 必须落标记放弃。
// 不收敛时它永久留在 pending 集合、每轮白耗一份预算；批次五百三十三的轮转让它「均匀地
// 空转」——症状是「一条都没推出去，日志里只有零星失败」。
func TestSweepCallbacksConvergesOrphanAlert(t *testing.T) {
	sink := &cbSink{status: http.StatusOK}
	srv := sink.server(t)
	svc, db := cbFixture(t)
	orphan := model.Alert{Source: "test", Fingerprint: "orphan", StartsAt: "2026-11-08T00:00:00Z",
		Status: "firing", SessionID: "sess-missing", Title: "孤儿告警", CallbackURL: srv.URL}
	if err := db.Create(&orphan).Error; err != nil {
		t.Fatal(err)
	}
	seedCB(t, db, "fp1", srv.URL)

	svc.SweepCallbacks(context.Background())

	var left int64
	if err := db.Model(&model.Alert{}).Where("notified_at IS NULL").Count(&left).Error; err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("会话不存在的告警行必须落标记收敛（否则永久占 pending），仍剩 %d 条", left)
	}
	if fps := sink.fps(); len(fps) != 1 || fps[0] != "fp1" {
		t.Fatalf("只有真实行应被回推（孤儿不得发请求），实际 %v", fps)
	}
}

// 读会话的**瞬时**故障不得落标记：那条回推还没被送过，标记了等于永久放弃。
func TestSweepCallbacksKeepsPendingOnTransientReadError(t *testing.T) {
	sink := &cbSink{status: http.StatusOK}
	srv := sink.server(t)
	svc, db := cbFixture(t)
	seedCB(t, db, "fp1", srv.URL)

	injectSessionReadFailure(t, db)
	// 自检：注入没命中就等于什么都没验。
	if _, err := repo.GetSession(context.Background(), db, "sess-fp1"); err == nil || repo.IsNotFound(err) {
		t.Fatalf("注入未生效：读会话应报瞬时故障而不是 404（err=%v）", err)
	}
	svc.SweepCallbacks(context.Background())

	var left int64
	if err := db.Model(&model.Alert{}).Where("notified_at IS NULL").Count(&left).Error; err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Fatalf("瞬时读故障不得落标记（否则这条回推永久放弃），未标记应仍为 1 条，实际 %d", left)
	}
	if fps := sink.fps(); len(fps) != 0 {
		t.Fatalf("读会话失败不应发出回推，实际 %v", fps)
	}
}
