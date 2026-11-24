// 健康告警真实装配链（批681）：SweepHealth → healthHook → notifier.AutomationHealth →
// effects 可靠队列 → HTTP 送达。单测各自钉口径；这里钉「生产装配形态真的能送出去」。
package automation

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
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

func TestSweepHealthDeliversThroughNotifierQueue(t *testing.T) {
	// 独立内存库：Effect 表不在 AutoFixture 的迁移面里（队列专用表）。
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Automation{}, &model.AutomationRun{}, &model.Effect{}); err != nil {
		t.Fatal(err)
	}

	var hits int32
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	n := common.NewNotifier(srv.URL, "raw", "https://console.example")
	n.SkipOutboundGuard = true
	q := effects.New(effects.Options{DB: db, Lease: time.Minute})
	if err := q.Register(effects.KindPush, n.PushHandler()); err != nil {
		t.Fatal(err)
	}
	n.SetEffectQueue(q)

	// 生产同款装配（run_services.go）：healthHook 指向 notifier.AutomationHealth。
	svc := NewAutomationSvc(db, nil, nil, n)
	svc.sessionCreator = func(_ context.Context, _, _, _, _, _, _, _ string) (*model.Session, error) {
		return &model.Session{SessionID: "sess-x", Status: "created"}, nil
	}
	svc.SetHealthHook(func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error {
		return n.AutomationHealth(a, streak, threshold, autoPaused, lastReason, "https://console.example")
	})

	a := &model.Automation{
		ID: "auto-e2e", Title: "每日巡检", Enabled: true, TriggerType: "cron", CronExpr: "0 9 * * *",
		Entry: "patrol", Input: "巡检", Status: model.AutomationStatusActive, OverlapPolicy: "skip",
	}
	if err := db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	// 三条连续失败（id 递增=时间序）。
	base := time.Now().Unix()
	for i := 0; i < 3; i++ {
		if err := db.Create(&model.AutomationRun{
			AutomationID: a.ID, FireTS: base + int64(i), Status: model.AutomationRunCreated,
			Outcome: model.AutomationRunOutcomeFailed,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	svc.SweepHealth(context.Background())

	var rows []model.Effect
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("队列行=%d want 1（健康卡先落库）", len(rows))
	}
	if want := common.AutomationHealthKey(a.ID + ":3"); rows[0].Key != want {
		t.Fatalf("幂等键=%q want %q", rows[0].Key, want)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("入队阶段不该已送出")
	}
	if _, err := q.RunOnce(context.Background(), effects.KindPush, 1); err != nil {
		t.Fatalf("队列执行: %v", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("HTTP 送达=%d want 1", hits)
	}
	if !strings.Contains(string(body), "连续 3 次失败") {
		t.Fatalf("推送体缺健康文案: %s", string(body))
	}
}
