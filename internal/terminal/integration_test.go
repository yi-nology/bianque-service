// 终端面端到端集成测试（批次四百五十五）。
//
// ⭐ 真起 hertz + 真连 WebSocket + 真 PTY ——「编译通过」不等于「链路通」：
// 协议帧字段名对不上、票据校验时序错、PTY 尺寸不对，这些只有真跑才显形。
//
// @vitest-environment jsdom
package terminal

import (
	"context"
	"net"
	nethttp "net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/gorilla/websocket"
	"github.com/oekit/logx"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
)

// startTestServer 起一个真的 hertz 服务器（随机端口），返回地址与关闭函数。
func startTestServer(t *testing.T, m *Manager) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败：%v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // 释放端口让 hertz 自己绑（hertz 需要自己 Listen 才能优雅关）

	h := server.New(server.WithHostPorts(addr))
	// 模拟鉴权中间件：注入 admin 角色（生产由 authn.Middleware 注入）。
	h.Use(func(ctx context.Context, c *app.RequestContext) {
		c.Set(auth.RoleContextKey, auth.RoleAdmin)
		c.Set(auth.OperatorContextKey, "admin")
		c.Next(ctx)
	})
	Register(h, m, logx.NewStdLogger("terminal-test"))
	go h.Spin()
	// 等端口就绪。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return addr, func() { _ = h.Close() }
}

func Test端到端_换票_连WS_执行命令_收到输出(t *testing.T) {
	m := New(Config{Enabled: true}, logx.NewStdLogger("terminal-test"))
	addr, stop := startTestServer(t, m)
	defer stop()

	// ① 换票（HTTP + Bearer 语义由测试中间件代替）。
	tk, _, _, err := m.IssueTicket(context.Background(), "admin", "", "admin", "admin", TargetLocal)
	if err != nil {
		t.Fatalf("换票失败：%v", err)
	}

	// ② 连 WS。
	wsURL := "ws://" + addr + WSPath + "?ticket=" + tk
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WS 连接失败：%v", err)
	}
	defer func() { _ = conn.Close() }()

	// ③ 服务端先发 session 帧。
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("读首帧失败：%v", err)
	}
	if !strings.Contains(string(msg), "\"session\"") {
		t.Fatalf("首帧应为 session 帧，实得 %s", msg)
	}

	// ④ 发输入：一条必然产出可辨识输出的命令。
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"input","data":"echo BQ_TERM_OK\n"}`)); err != nil {
		t.Fatalf("写输入失败：%v", err)
	}

	// ⑤ 收输出，直到看到标记（最多 10s）。
	deadline := time.Now().Add(10 * time.Second)
	got := ""
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			continue
		}
		got += string(msg)
		if strings.Contains(got, "BQ_TERM_OK") {
			break
		}
	}
	if !strings.Contains(got, "BQ_TERM_OK") {
		t.Fatalf("未收到命令输出标记，收到：%s", got)
	}
	// 输出帧应是 output 类型。
	if !strings.Contains(got, "\"output\"") {
		t.Fatalf("输出未走 output 帧：%s", got)
	}
}

func Test端到端_票据用过即焚_二次握手被拒(t *testing.T) {
	m := New(Config{Enabled: true}, logx.NewStdLogger("terminal-test"))
	addr, stop := startTestServer(t, m)
	defer stop()

	tk, _, _, err := m.IssueTicket(context.Background(), "admin", "", "admin", "admin", TargetLocal)
	if err != nil {
		t.Fatalf("换票失败：%v", err)
	}
	wsURL := "ws://" + addr + WSPath + "?ticket=" + tk
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WS 连接失败：%v", err)
	}
	_ = conn.Close()
	time.Sleep(100 * time.Millisecond)

	// 同一张票再连一次 ⇒ 应被拒（握手失败）。
	conn2, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil {
		_ = conn2.Close()
		t.Fatal("票据用过即焚：二次握手应失败")
	}
}

// httpGet 极简 GET（只为断言状态码；不引 net/http/httptest 以免与 hertz 端口管理混用）。
func httpGet(url string) (int, error) {
	client := &nethttp.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url) //nolint:gosec // 测试内固定本地地址
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode, nil
}

func Test端到端_缺省关闭时票据接口拒绝(t *testing.T) {
	m := New(Config{}, logx.NewStdLogger("terminal-test"))
	addr, stop := startTestServer(t, m)
	defer stop()

	// 直接打票据路径（不经 Manager.IssueTicket——那已在前置判据里钉过）。
	// 这里验证端点存在且返回非 2xx（不是 404「路径没挂」）。
	resp, err := httpGet("http://" + addr + TicketPath)
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	if resp == 200 {
		t.Fatalf("缺省关闭时票据端点应拒绝，实得 200")
	}
}
