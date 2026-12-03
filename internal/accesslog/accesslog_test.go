package accesslog

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// fakeAddr 是可控的对端地址。
type fakeAddr struct {
	s string
}

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return a.s }

// fakeConn 只为把 RequestContext 的对端地址设成可控值——XFF 采信判定取决于
// 对端是否落在可信反代网段内。其余方法本用例不会触达。
type fakeConn struct {
	net.Conn
	remote net.Addr
}

func (c *fakeConn) RemoteAddr() net.Addr                  { return c.remote }
func (c *fakeConn) LocalAddr() net.Addr                   { return fakeAddr{s: "0.0.0.0:0"} }
func (c *fakeConn) Peek(n int) ([]byte, error)            { return nil, io.EOF }
func (c *fakeConn) Skip(n int) error                      { return io.EOF }
func (c *fakeConn) Release() error                        { return nil }
func (c *fakeConn) Len() int                              { return 0 }
func (c *fakeConn) ReadByte() (byte, error)               { return 0, io.EOF }
func (c *fakeConn) ReadBinary(n int) ([]byte, error)      { return nil, io.EOF }
func (c *fakeConn) Malloc(n int) ([]byte, error)          { return nil, io.EOF }
func (c *fakeConn) WriteBinary(b []byte) (int, error)     { return len(b), nil }
func (c *fakeConn) Flush() error                          { return nil }
func (c *fakeConn) SetReadTimeout(t time.Duration) error  { return nil }
func (c *fakeConn) SetWriteTimeout(t time.Duration) error { return nil }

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
	l := New(db, nil)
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
	// 安全批 2026-09-22：未声明可信反代（New(db, nil)）时 XFF 不采信，IP 记直连地址
	//（伪造 XFF 重置匿名 IP 配额的对抗面收口；RemoteIP 恒记对端供甄别）。
	if row.IP != row.RemoteIP || row.SessionID != "sess-1" || row.UserAgent != "e2e-probe/1.0" {
		t.Fatalf("采集字段不符（XFF 应被忽略）: %+v", row)
	}
	if row.Identity != "anon:browser-1" || row.Role != "anonymous" {
		t.Fatalf("匿名身份应为 anon:browser-1: %+v", row)
	}
	if row.Method != "GET" {
		t.Fatalf("method 应 GET: %+v", row)
	}
}

// T6b：可信反代网段内才采信 XFF（上游口径：XFF 从右向左扫描、取第一个非可信跳；
// 整条链都落在可信网段内时回退到最左端=原始发起方）。
func TestXFFTrustedProxy(t *testing.T) {
	db := openLogDB(t)
	var mu sync.Mutex
	var captured []model.AccessLog
	l := New(db, []string{"0.0.0.0/0"})
	l.probe = func(r model.AccessLog) {
		mu.Lock()
		captured = append(captured, r)
		mu.Unlock()
	}
	defer l.Stop()

	h := l.Middleware()
	c := app.NewContext(1)
	c.Request.Header.SetMethod("GET")
	c.Request.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
	c.Request.URI().SetPath("/api/v1/sessions/sess-1")
	h(context.Background(), c)

	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 1 {
		t.Fatalf("应采集 1 条, got %d", len(captured))
	}
	// 整条链都在可信网段内（trust-all）⇒ 回退到最左端的原始发起方
	if row := captured[0]; row.IP != "203.0.113.7" {
		t.Fatalf("整链可信时应取 XFF 最左端原始发起方 203.0.113.7, got %q", row.IP)
	}
}

// T6c：多反代链下取最右起的第一个非可信跳——中间代理地址不再被当成客户端 IP。
func TestXFFTrustedProxySkipsTrustedHops(t *testing.T) {
	db := openLogDB(t)
	var mu sync.Mutex
	var captured []model.AccessLog
	l := New(db, []string{"10.0.0.0/8"})
	l.probe = func(r model.AccessLog) {
		mu.Lock()
		captured = append(captured, r)
		mu.Unlock()
	}
	defer l.Stop()

	h := l.Middleware()
	c := app.NewContext(1)
	// 对端是内网地址（可信反代）
	c.SetConn(&fakeConn{remote: fakeAddr{s: "10.0.0.9:12345"}})
	c.Request.Header.SetMethod("GET")
	c.Request.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
	c.Request.URI().SetPath("/api/v1/sessions/sess-1")
	h(context.Background(), c)

	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 1 {
		t.Fatalf("应采集 1 条, got %d", len(captured))
	}
	// 从右向左：10.0.0.1 是可信代理⇒跳过；203.0.113.7 非可信⇒取它
	if row := captured[0]; row.IP != "203.0.113.7" {
		t.Fatalf("应取最右起第一个非可信跳 203.0.113.7, got %q", row.IP)
	}
}

// T6d：对端不在可信反代网段内 ⇒ 代理头一律不采信（直连方不能靠伪造 XFF 换 IP）。
func TestXFFUntrustedPeerIgnored(t *testing.T) {
	db := openLogDB(t)
	var mu sync.Mutex
	var captured []model.AccessLog
	l := New(db, []string{"10.0.0.0/8"})
	l.probe = func(r model.AccessLog) {
		mu.Lock()
		captured = append(captured, r)
		mu.Unlock()
	}
	defer l.Stop()

	h := l.Middleware()
	c := app.NewContext(1)
	// 对端是公网地址（不可信）
	c.SetConn(&fakeConn{remote: fakeAddr{s: "203.0.113.200:12345"}})
	c.Request.Header.SetMethod("GET")
	c.Request.Header.Set("X-Forwarded-For", "1.2.3.4")
	c.Request.URI().SetPath("/api/v1/sessions/sess-1")
	h(context.Background(), c)

	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 1 {
		t.Fatalf("应采集 1 条, got %d", len(captured))
	}
	if row := captured[0]; row.IP != "203.0.113.200" {
		t.Fatalf("不可信对端应记直连地址 203.0.113.200, got %q", row.IP)
	}
}

// T6：批量落库——Stop 后 channel 余量全部入库。
func TestFlushOnStop(t *testing.T) {
	db := openLogDB(t)
	l := New(db, nil)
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
