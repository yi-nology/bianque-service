package accesslog

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func openLogDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.AccessLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// T6：中间件采集——XFF/RemoteIP/UA/身份/会话 ID 提取；探活路径跳过。
func TestMiddlewareCapture(t *testing.T) {
	db := openLogDB(t)
	var mu sync.Mutex
	var captured []model.AccessLog
	l := New(db)
	l.probe = func(r model.AccessLog) {
		mu.Lock()
		captured = append(captured, r)
		mu.Unlock()
	}
	defer l.Stop()

	h := l.Middleware()
	req := func(path, cid string) {
		c := app.NewContext(1)
		c.Request.Header.SetMethod("GET")
		c.Request.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
		c.Request.Header.Set("User-Agent", "e2e-probe/1.0")
		if cid != "" {
			c.Request.Header.Set("X-Client-ID", cid)
		}
		c.Request.URI().SetPath(path)
		h(context.Background(), c)
	}

	req("/api/v1/sessions/sess-1/events", "browser-1")
	req("/health", "browser-1") // 跳过面

	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 1 {
		t.Fatalf("应只采集 1 条（/health 跳过）, got %d", len(captured))
	}
	row := captured[0]
	if row.IP != "203.0.113.7" || row.SessionID != "sess-1" || row.UserAgent != "e2e-probe/1.0" {
		t.Fatalf("采集字段不符: %+v", row)
	}
	if row.Identity != "anon:browser-1" || row.Role != "anonymous" {
		t.Fatalf("匿名身份应为 anon:browser-1: %+v", row)
	}
	if row.Method != "GET" {
		t.Fatalf("method 应 GET: %+v", row)
	}
}

// T6：批量落库——Stop 后 channel 余量全部入库。
func TestFlushOnStop(t *testing.T) {
	db := openLogDB(t)
	l := New(db)
	h := l.Middleware()
	for i := 0; i < 5; i++ {
		c := app.NewContext(1)
		c.Request.Header.SetMethod("POST")
		c.Request.URI().SetPath("/api/v1/sessions")
		h(context.Background(), c)
	}
	l.Stop() // flush 余量

	var n int64
	db.Model(&model.AccessLog{}).Count(&n)
	if n != 5 {
		t.Fatalf("Stop 后应全量入库 5 条, got %d", n)
	}
	if l.Dropped() != 0 {
		t.Fatalf("不应有丢弃, got %d", l.Dropped())
	}
}
