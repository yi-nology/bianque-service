package main

// 身份违规通知「送达才落标记」（批次五百三十二）：实时路此前在异步推送后立即落标记，
// webhook 抖动时违规通知永久丢失——而它自己的 2min 补推扫帚恰好因此看不见这条事件。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

func identityPushFixture(t *testing.T, status int) (*gorm.DB, *service.Notifier, model.Event) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	n := service.NewNotifier(srv.URL, "raw", "")
	n.SkipOutboundGuard = true // httptest 回环夹具
	ev := model.Event{SessionID: "sess-iv", Type: "tool_identity_violation", Level: "warn",
		Payload: json.RawMessage(`{"violation":"declared!=actual"}`)}
	if err := db.Create(&ev).Error; err != nil {
		t.Fatal(err)
	}
	return db, n, ev
}

func notifiedAtOf(t *testing.T, db *gorm.DB, id uint64) *model.Event {
	t.Helper()
	var row model.Event
	if err := db.Where("id = ?", id).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	return &row
}

func TestPushIdentityViolationMarksOnlyOnDelivery(t *testing.T) {
	ctx := context.Background()
	payload := map[string]any{"violation": "declared!=actual", "agent": "os-basics"}

	// 1) webhook 5xx：返回错误且**不落标记**（事件留在 24h 补推窗里）
	db, bad, ev := identityPushFixture(t, http.StatusInternalServerError)
	if err := pushIdentityViolation(ctx, db, bad, ev.SessionID, payload, ev.ID); err == nil {
		t.Fatal("500 应判为未送达")
	}
	if notifiedAtOf(t, db, ev.ID).NotifiedAt != nil {
		t.Fatal("未送达不得落 notified_at（否则补推扫帚永远看不见这条违规）")
	}

	// 2) 2xx：落标记（此后补推不再重复打扰）
	db2, ok, ev2 := identityPushFixture(t, http.StatusOK)
	if err := pushIdentityViolation(ctx, db2, ok, ev2.SessionID, payload, ev2.ID); err != nil {
		t.Fatalf("200 应判为送达: %v", err)
	}
	if notifiedAtOf(t, db2, ev2.ID).NotifiedAt == nil {
		t.Fatal("送达后必须落 notified_at")
	}
}
