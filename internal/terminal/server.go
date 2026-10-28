// 控制台页面终端的 HTTP/WS 端点（批次四百五十五）。
//
// 端点：
//
//	GET /api/v1/console/terminal/ticket      换一次性票据（Bearer 鉴权 + 能力词闸）
//	GET /console/terminal/ws?ticket=<id>      WebSocket 升级（票据鉴权）
//
// ⭐ WS 路径**刻意不放 /api/v1 下**：浏览器 WS 握手带不了 Authorization 头，
// 若挂在 /api/ 下会被 auth 中间件当匿名请求拒掉；票据方案让 WS 端点自带凭证。
package terminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/hertz-contrib/websocket"
	"github.com/oekit/logx"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
)

// WSPath WebSocket 端点路径。
const WSPath = "/console/terminal/ws"

// TicketPath 票据端点路径。
const TicketPath = "/api/v1/console/terminal/ticket"

// 帧类型（与前端 web/src/components/workbench/terminal/useTerminalSession.ts 同构）。
const (
	frameInput  = "input"
	frameResize = "resize"
	frameClose  = "close"
	frameOutput = "output"
	frameExit   = "exit"
	frameError  = "error"
	frameHello  = "session"
)

// clientFrame 客户端→服务端帧。
type clientFrame struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// serverFrame 服务端→客户端帧。
type serverFrame struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Code *int   `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
}

// upgrader WS 升级器。CheckOrigin 留 nil ⇒ 用库默认（Origin 存在且主机名不同
// 则拒）——**不要**写成恒 true（那是经典的 CSRF→WS 洞）。
var upgrader = websocket.HertzUpgrader{}

// Register 挂载终端端点。
func Register(h *server.Hertz, m *Manager, log logx.Logger) {
	h.GET(TicketPath, func(ctx context.Context, c *app.RequestContext) {
		if !m.Enabled() {
			mw.ErrorResp(c, consts.StatusForbidden, "终端面未开启（配置 console.terminal.enabled）")
			return
		}
		// 能力词闸：终端面给的是**服务端 shell**，只持 admin。
		role := c.GetString(auth.RoleContextKey)
		if !auth.Can(role, auth.PermConsoleTerminal) {
			mw.ErrorResp(c, consts.StatusForbidden, "无终端面权限（需 admin）")
			return
		}
		user := c.GetString(auth.OperatorContextKey)
		if user == "" {
			user = role
		}
		// 目标：local=本机；host=会话诊断目标主机（**服务端解析**，客户端不能指定）。
		sessionID := string(c.Query("session_id"))
		target := string(c.Query("target"))
		if target == "" {
			target = TargetLocal
		}
		if target != TargetLocal && sessionID == "" {
			mw.ErrorResp(c, consts.StatusBadRequest, "目标主机终端需要 session_id")
			return
		}
		id, exp, resolved, err := m.IssueTicket(ctx, user, sessionID, user, role, target)
		if err != nil {
			mw.ErrorResp(c, consts.StatusBadRequest, err.Error())
			return
		}
		// 标准信封（前端 api 客户端按 {code,message,data} 解包）
		mw.SuccessResp(c, map[string]any{
			"ticket":     id,
			"expires_at": exp.Unix(),
			"ws_path":    WSPath,
			"target":     resolved,
			"ttl_ms":     m.cfg.TicketTTL.Milliseconds(),
		})
	})

	h.GET(WSPath, func(ctx context.Context, c *app.RequestContext) {
		ticketID := string(c.Query("ticket"))
		if ticketID == "" {
			mw.ErrorResp(c, consts.StatusUnauthorized, "缺少票据")
			return
		}
		user, target, err := m.ConsumeTicket(ticketID)
		if err != nil {
			// 票据用过即焚 ⇒ 重复握手拿到的是「已使用」，直接 401。
			mw.ErrorResp(c, consts.StatusUnauthorized, "票据无效或已使用")
			return
		}
		_ = upgrader.Upgrade(c, func(conn *websocket.Conn) {
			serveWS(m, conn, user, target, log)
		})
	})
}

// serveWS 一条 WS 连接的桥接：WS ⇄ PTY。
func serveWS(m *Manager, conn *websocket.Conn, user, target string, log logx.Logger) {

	// 写侧串行化：输出泵与退出回调都写同一连接 ⇒ 必须加锁（否则帧交错）。
	var writeMu sync.Mutex
	// closed 闸：连接断开后输出泵可能还在跑（PTY 的读循环不随 WS 断开立刻停），
	// 此时写已关闭的连接会**panic**（hertz-contrib 的 Conn 内部状态被并发销毁）。
	// goroutine 里 panic = 整进程崩 ⇒ 必须挡。
	// ⭐ 这是端到端集成测试实弹抓到的：单跑通过、连跑 panic（时序依赖）。
	var closed atomic.Bool
	write := func(f serverFrame) {
		if closed.Load() {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if closed.Load() {
			return
		}
		b, err := json.Marshal(f)
		if err != nil {
			return
		}
		// 写超时 + panic 兜底：网络写面任何异常都不能带崩进程。
		defer func() {
			if r := recover(); r != nil {
				closed.Store(true)
			}
		}()
		_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		_ = conn.WriteMessage(websocket.TextMessage, b)
	}
	// 连接结束即封口：此后任何写都被丢弃。
	defer func() {
		closed.Store(true)
		_ = conn.Close()
	}()

	sessionID := newSessionID()
	session, err := m.Open(sessionID, user, target, 80, 24, func(text string) {
		write(serverFrame{Type: frameOutput, Data: text})
	}, func(code int) {
		write(serverFrame{Type: frameExit, Code: &code})
	})
	if err != nil {
		write(serverFrame{Type: frameError, Msg: err.Error()})
		return
	}
	defer m.Close(sessionID)

	write(serverFrame{Type: frameHello, Data: sessionID})

	// 读侧：客户端帧 → PTY。
	for {
		mt, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.TextMessage {
			continue
		}
		var fr clientFrame
		if err := json.Unmarshal(msg, &fr); err != nil {
			write(serverFrame{Type: frameError, Msg: "帧格式错误"})
			continue
		}
		switch fr.Type {
		case frameInput:
			if err := session.Write([]byte(fr.Data)); err != nil {
				write(serverFrame{Type: frameError, Msg: err.Error()})
			}
		case frameResize:
			_ = session.Resize(fr.Cols, fr.Rows)
		case frameClose:
			return
		default:
			write(serverFrame{Type: frameError, Msg: "未知帧类型"})
		}
	}
}

// newSessionID 会话 id（短随机 hex）。
func newSessionID() string {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return fallbackID()
	}
	return hex.EncodeToString(raw)
}

// wsWriteTimeout 单帧写超时（防慢客户端把服务端写协程挂死）。
const wsWriteTimeout = 30 * time.Second
