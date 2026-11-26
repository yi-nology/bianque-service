package openaicompat

// 本包自留的判据面（协议内核已在 gopkg/openaicompat）：①鉴权闸（无凭据 401 /
// 凭据正确才进协议层）；②宿主缝的行→事件转换；③地址缺省。协议翻译与流式投影
// 的值判据归上游（它自带单测），这里不复制第二份。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// TestHandlerAuthGate 恒时 Bearer 闸（mcpserver 同口径）：无/错凭据 401、对凭据
// 才进协议层（非法 JSON 400 而非 401，两码区分闸与协议层）、空 token 恒拒。
func TestHandlerAuthGate(t *testing.T) {
	s := New(nil, nil, nil, Config{Token: "sk-secret"})
	post := func(auth, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := post("", "{}"); code != http.StatusUnauthorized {
		t.Fatalf("无凭据应 401: %d", code)
	}
	if code := post("Bearer wrong", "{}"); code != http.StatusUnauthorized {
		t.Fatalf("错 token 应 401: %d", code)
	}
	if code := post("Bearer sk-secret", "not-json"); code != http.StatusBadRequest {
		t.Fatalf("对 token 应过闸（进入协议层 → 400）: %d", code)
	}
	// 空 token（防御态）：恒拒。
	s2 := New(nil, nil, nil, Config{})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer whatever")
	rec := httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("空 token 配置应恒拒: %d", rec.Code)
	}
}

// TestToUpstreamEvent 回放转换（payload JSON 反序列化；坏载荷跳过）。
func TestToUpstreamEvent(t *testing.T) {
	row := model.Event{ID: 7, SessionID: "sess-1", Type: eventbus.EventTextDelta,
		Payload: json.RawMessage(`{"text":"hi","seq":1}`), CreatedAt: time.Now()}
	ev, ok := toUpstreamEvent(row)
	if !ok || ev.ID != 7 || ev.Type != eventbus.EventTextDelta || ev.Payload["text"] != "hi" {
		t.Fatalf("转换失败: %+v ok=%v", ev, ok)
	}
	if _, ok := toUpstreamEvent(model.Event{Payload: json.RawMessage(`{bad`)}); ok {
		t.Fatal("坏载荷应跳过")
	}
}

func TestAddrOrDefault(t *testing.T) {
	if got := (Config{}).AddrOrDefault(); got != DefaultAddr {
		t.Fatalf("缺省地址: %s", got)
	}
	if got := (Config{Addr: "127.0.0.1:9999"}).AddrOrDefault(); got != "127.0.0.1:9999" {
		t.Fatalf("自定义地址: %s", got)
	}
}

// dbEventSource 桥 goroutine 的退订契约：内核 eventbus.Hub 的 unsub 不 close 通道，
// 桥必须自持 done——否则客户端断开后桥永久阻塞在发送上，每条流泄漏一个 goroutine
// （与 internal/extapi SSE 桥同一纪律，批次五百七十实弹）。
func TestDBEventSourceUnsubStopsBridge(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatal(err)
	}
	hub := eventbus.NewHub()
	src := &dbEventSource{hub: hub, db: db}
	out, unsub := src.Subscribe("sess-bridge")

	// 灌满 out（256 缓冲）后不再读：桥停在发送上，正是「客户端已断开」的形态。
	for i := 0; i < 300; i++ {
		hub.Publish(eventbus.Event{ID: uint64(i + 1), SessionID: "sess-bridge",
			Type: eventbus.EventTextDelta, Payload: map[string]any{"text": "x"}})
	}
	unsub()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-out:
			if !ok {
				return // 桥已退出并关闭 out：契约成立
			}
		case <-deadline:
			t.Fatal("退订后桥 goroutine 未退出（out 未关闭）⇒ 每条流泄漏一个 goroutine")
		}
	}
}
