// wecom_aibot.go — 企业微信智能机器人通道（批次一百四十六，IM 通道广度收官笔，
// 一百四十五挂账清偿）：aibot WS 长连接（出站连接型，与飞书/钉钉/QQ 同形态）收
// 群/单聊文本消息 + markdown 回投。与 wecom（企业应用回调+应用消息，批次一百零一）
// 并存：两形态各管一摊——智能机器人是群聊/单聊直加机器人的新产品面。
//
// 官方 wecom-aibot-go-sdk v0.0.2 评估后弃用：Disconnect 与读协程对 m.ws 无锁竞争
// （go test -race 实证，上游病）+ 零 tag 单维护者仓 + go.mod placeholder+replace
// 异味——协议仅四帧（aibot_subscribe 认证/ping 心跳/aibot_msg_callback 推送/
// aibot_send_msg 发送），按 QQ 通道（批次一百四十三）同款工程形态手写：探活先行
// 显形 + 断链退避重连（连续认证失败 5 次终态显形，区别于 SDK 的静默放弃）+ 读超时
// 看门狗 + 回投 req_id 应答匹配。零第三方依赖（gorilla/websocket 已直接消费）。
//
// 凭证：企微智能机器人 BotID/BotSecret 双字段（lark 凭证 defs 同构）。
//
// 已知边界（v1 如实声明）：①回投为 WS 主动发送（智能机器人支持群/单聊直发，无
// QQ 式被动窗口约束）；②同 BotID 服务端单连接互踢（新连接建立服务端断旧）——
// 多副本部署时长连接恰落一个副本，其余副本回投报未连接显形（QQ/钉钉同款边界）；
// ③文本长度不做本地截断，超长由服务侧 errcode 显形（官方上限口径未核实，不臆造
// 数值）。
package im

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	ekituidgen "github.com/oekit/kitx/uidgen"
)

// 测试缝合点（qqTokenURL 同纪律）。
var (
	wecomAibotWSURL        = "wss://openws.work.weixin.qq.com" // 官方网关
	wecomAibotProbeTimeout = 8 * time.Second                   // 探活认证窗口
	wecomAibotMaxAuthFail  = 5                                 // 连续认证失败放弃阈值（终态显形）
)

// aibot 帧命令（官方协议字面量；与 SDK v0.0.2 WsCmd 常量一致）。
const (
	aibotCmdSubscribe = "aibot_subscribe"
	aibotCmdPing      = "ping"
	aibotCmdCallback  = "aibot_msg_callback"
	aibotCmdSendMsg   = "aibot_send_msg"
)

// ErrAibotAuth 企微智能机器人认证失败（网关 errcode 非零）。
//
// # 为什么要有这个哨兵（批次三百五十三）
//
// 此前这条事实**只以文案形态存在**：生产点拼 "认证失败 errcode=%d msg=%s"，
// 消费点用 strings.Contains(err.Error(), "认证失败 errcode=") 反解。同一仓内
// 往返靠文本传类型——文案一改（改措辞、换分隔符、加前缀）判定就静默失效，
// 而失效形态是「认证失败不再被识别」：连续认证失败计数不增长 → 退避重连一直
// 重试到凭证被吊销也不终态显形。
//
// 判据改由类型承载：生产点发哨兵，消费点 errors.Is。**错误文案逐字不变**
// （对外可见的诊断信息一字不改），只把判定面从文本换成 error 链。
//
// errcode 本身要保留在消息里（排障需要），但它**只供人读**，不再承担判定的职责。
var ErrAibotAuth = errors.New("aibot 认证失败")

// aibotAuthError 造一个带 errcode 的认证错误（哨兵 + 上下文）。
func aibotAuthError(code int, msg string) error {
	return fmt.Errorf("%w: errcode=%d msg=%s", ErrAibotAuth, code, msg)
}

// aibotFrame 网关帧（官方协议 op 无、cmd/headers/body/errcode 形态）。
type aibotFrame struct {
	Cmd     string `json:"cmd,omitempty"`
	Headers struct {
		ReqID string `json:"req_id"`
	} `json:"headers"`
	Body    json.RawMessage `json:"body,omitempty"`
	ErrCode int             `json:"errcode,omitempty"`
	ErrMsg  string          `json:"errmsg,omitempty"`
}

// aibotReqID 请求序号（前缀路由依据：认证/心跳应答按 reqID 前缀识别；随机源
// = uidgen.RandomHex 单源，批次四百七十九收编）。
func aibotReqID(prefix string) string {
	return prefix + "-" + ekituidgen.RandomHex(6)
}

// WecomAibotProbe 凭证探活：真 WS 认证一次（TestChannel 管理面 + Start 前置快速
// 失败——假凭证秒级显形，不进重连循环）。
func WecomAibotProbe(botID, botSecret string) error {
	if botID == "" || botSecret == "" {
		return fmt.Errorf("凭证缺失（bot_id/bot_secret 为空）")
	}
	deadline := time.Now().Add(wecomAibotProbeTimeout)
	conn, err := aibotDial(deadline)
	if err != nil {
		return fmt.Errorf("企微智能机器人网关不可达: %w", err)
	}
	defer conn.Close() //nolint:errcheck // 探活连接用毕即弃
	if err := aibotAuth(conn, botID, botSecret, deadline); err != nil {
		return fmt.Errorf("企微智能机器人认证失败: %w", err)
	}
	return nil
}

// aibotDial 拨号（测试假网关走 ws://；官方 wss 由默认 dialer TLS 承载）。
func aibotDial(deadline time.Time) (*websocket.Conn, error) {
	d := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := d.DialContext(context.Background(), wecomAibotWSURL, nil)
	if err != nil {
		return nil, err
	}
	_ = conn.SetReadDeadline(deadline)
	return conn, nil
}

// aibotAuth 认证握手：发 aibot_subscribe 帧 → 同 reqID 应答 errcode 判定。
func aibotAuth(conn *websocket.Conn, botID, botSecret string, deadline time.Time) error {
	req := aibotFrame{Cmd: aibotCmdSubscribe}
	req.Headers.ReqID = aibotReqID(aibotCmdSubscribe)
	body, _ := json.Marshal(map[string]string{"bot_id": botID, "secret": botSecret})
	req.Body = body
	_ = conn.SetWriteDeadline(deadline)
	if err := conn.WriteJSON(req); err != nil {
		return fmt.Errorf("认证帧发送失败: %w", err)
	}
	for {
		var resp aibotFrame
		if err := conn.ReadJSON(&resp); err != nil {
			return fmt.Errorf("认证应答读取失败: %w", err)
		}
		if resp.Headers.ReqID != req.Headers.ReqID {
			continue // 非本请求应答（乱序推送）
		}
		if resp.ErrCode != 0 {
			// 发哨兵（判定面=error 链）。
			//
			// 顺带修掉一处**漏判**：此前此处拼的是 "errcode=%d msg=%s"，**没有**
			// "认证失败" 前缀，而消费侧判的是 strings.Contains(err.Error(), "认证失败
			// errcode=")——于是这条路径产出的认证失败**判不出来**。文本判定的漏判
			// 形态是静默的：与它同名的另一处（读循环里的认证应答）判得出来，
			// 于是「有时认得出有时认不出」的表现被当成偶发，没人去查。
			return aibotAuthError(resp.ErrCode, resp.ErrMsg)
		}
		return nil
	}
}

// WecomAibotChannel 企业微信智能机器人通道实现。
type WecomAibotChannel struct {
	id, botID, botSecret string

	stateMu    sync.Mutex
	connected  bool
	hbInterval time.Duration
	conn       *websocket.Conn // 当前连接快照（Send 写侧；随 runSession 生命周期挂摘）

	writeMu sync.Mutex // 单连接写协程互斥（心跳协程/认证帧/回投经此串行）

	pendingMu sync.Mutex
	pending   map[string]chan aibotFrame // reqID → 应答槽（回投 ack 匹配）
}

// NewWecomAibotChannel 构造（批次九十三起凭证值由 svc 层解密直传——缺失经探活显形）。
func NewWecomAibotChannel(id, botID, botSecret string) *WecomAibotChannel {
	return &WecomAibotChannel{id: id, botID: botID, botSecret: botSecret,
		pending: map[string]chan aibotFrame{}}
}

func (w *WecomAibotChannel) ID() string   { return w.id }
func (w *WecomAibotChannel) Kind() string { return "wecom_aibot" }

// Connected 认证完成且连接在位（断链即假——管理面运行态口径）。
func (w *WecomAibotChannel) Connected() bool {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	return w.connected
}

// Start 阻塞运行 WS 长连接（ctx 取消退出）：探活先行显形 → 断链退避重连（退避
// 单源见 reconnect.go：1s 起指数倍增、60s 封顶 + 比例抖动）——连续认证失败达阈值
// 即终态返回错误（区别于 SDK 的静默放弃，条目状态面显形）。
func (w *WecomAibotChannel) Start(ctx context.Context, handler func(InboundMessage)) error {
	if err := WecomAibotProbe(w.botID, w.botSecret); err != nil {
		return fmt.Errorf("通道 %s 凭证探活失败: %w", w.id, err)
	}
	attempt := 0
	authFails := 0
	for {
		runErr := w.runSession(ctx, handler)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w.stateMu.Lock()
		w.connected = false
		w.stateMu.Unlock()
		if isAibotAuthErr(runErr) {
			authFails++
			if authFails >= wecomAibotMaxAuthFail {
				return fmt.Errorf("通道 %s 连续认证失败 %d 次（凭证被吊销？）: %w", w.id, authFails, runErr)
			}
		} else {
			authFails = 0
		}
		attempt++
		delay := reconnectDelay(attempt, runErr)
		fmt.Printf("[im] wecom_aibot 通道 %s 断链重连（%v 后）: %v\n", w.id, delay, runErr) // stderr 语义
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// isAibotAuthErr 认证类错误判定（读 error 链的哨兵，不看文案）。
//
// 批次三百五十三：此前是 strings.Contains(err.Error(), "认证失败 errcode=")——
// 同仓内用文本往返传类型，文案一改判定即静默失效。改判 ErrAibotAuth 哨兵。
func isAibotAuthErr(err error) bool {
	return err != nil && errors.Is(err, ErrAibotAuth)
}

// runSession 一次连接全生命周期：拨号 → 认证 → 心跳协程 + 读循环（看门狗/分发/
// 应答匹配）。返回即断链。
func (w *WecomAibotChannel) runSession(ctx context.Context, handler func(InboundMessage)) error {
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wecomAibotWSURL, nil)
	if err != nil {
		return fmt.Errorf("网关拨号失败: %w", err)
	}
	w.stateMu.Lock()
	w.conn = conn
	w.stateMu.Unlock()
	defer func() {
		w.stateMu.Lock()
		w.conn = nil
		w.stateMu.Unlock()
		conn.Close() //nolint:errcheck // 断链关闭，读侧已持有真实错误
	}()

	// ctx 取消立即砸连接解除读阻塞（Close 幂等安全）。
	sessCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-sessCtx.Done():
			_ = conn.Close()
		case <-stop:
		}
	}()

	hb := 30 * time.Second
	if err := w.handshake(conn); err != nil {
		return err
	}
	w.stateMu.Lock()
	w.connected = true
	w.hbInterval = hb
	w.stateMu.Unlock()

	// 心跳协程（写侧经 writeMu 串行；写失败=断链，cancel 收敛）。
	tick := time.NewTicker(hb)
	defer tick.Stop()
	go func() {
		for {
			select {
			case <-sessCtx.Done():
				return
			case <-tick.C:
				ping := aibotFrame{Cmd: aibotCmdPing}
				ping.Headers.ReqID = aibotReqID(aibotCmdPing)
				if err := w.writeFrame(conn, ping); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// 读超时看门狗：2.5 拍无任何下行（心跳 ack/推送）判僵死断链。
	for {
		_ = conn.SetReadDeadline(time.Now().Add(5 * hb / 2))
		var f aibotFrame
		if err := conn.ReadJSON(&f); err != nil {
			return fmt.Errorf("网关读断: %w", err)
		}
		switch {
		case strings.HasPrefix(f.Headers.ReqID, aibotCmdPing):
			// 心跳 ack
		case strings.HasPrefix(f.Headers.ReqID, aibotCmdSubscribe):
			// 认证应答（重连会话期不应出现；errcode 非零按认证失败上报）
			if f.ErrCode != 0 {
				// 发哨兵（判定面=error 链），errcode 只留在消息里供人读。
				return aibotAuthError(f.ErrCode, f.ErrMsg)
			}
		case f.Cmd == aibotCmdCallback:
			w.dispatch(f, handler)
		default:
			w.resolvePending(f)
		}
		if err := sessCtx.Err(); err != nil {
			return err
		}
	}
}

// handshake 认证握手（运行会话期；应答按 reqID 匹配）。
func (w *WecomAibotChannel) handshake(conn *websocket.Conn) error {
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	if err := aibotAuth(conn, w.botID, w.botSecret, time.Now().Add(15*time.Second)); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Time{})
	return nil
}

// dispatch CALLBACK 帧分发：仅 text 消息归一投递（纯图/事件不惊动诊断）。
func (w *WecomAibotChannel) dispatch(f aibotFrame, handler func(InboundMessage)) {
	var msg struct {
		MsgID    string `json:"msgid"`
		ChatID   string `json:"chatid"`
		ChatType string `json:"chattype"`
		MsgType  string `json:"msgtype"`
		From     struct {
			UserID string `json:"userid"`
		} `json:"from"`
		Text struct {
			Content string `json:"content"`
		} `json:"text"`
	}
	if err := json.Unmarshal(f.Body, &msg); err != nil || msg.MsgID == "" || msg.MsgType != "text" {
		return
	}
	chatType := "p2p"
	if strings.EqualFold(strings.TrimSpace(msg.ChatType), "group") {
		chatType = "group"
	}
	subject := strings.TrimSpace(msg.ChatID)
	if subject == "" {
		subject = strings.TrimSpace(msg.From.UserID)
	}
	text := strings.TrimSpace(msg.Text.Content)
	if subject == "" || text == "" {
		return
	}
	handler(InboundMessage{
		Channel: w.id, // 平面路由键（缺省空串会被 channel() 判 nil 静默丢消息，实弹审查在案）
		Kind:    "wecom_aibot", Subject: subject, ChatType: chatType,
		Sender: strings.TrimSpace(msg.From.UserID), Text: text, MsgID: msg.MsgID,
	})
}

// Send markdown 回投：aibot_send_msg 帧 chat_type 1/2 双档 + reqID 应答匹配
// （智能机器人支持直发，无 QQ 式被动窗口）；ack errcode 非零显形。
func (w *WecomAibotChannel) Send(subject, chatType, text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if !w.Connected() {
		return fmt.Errorf("企微智能机器人通道未连接（断链重连中；该轮回投失败显形）")
	}
	chatT := 1 // 单聊
	if chatType == "group" {
		chatT = 2
	}
	req := aibotFrame{Cmd: aibotCmdSendMsg}
	req.Headers.ReqID = aibotReqID(aibotCmdSendMsg)
	body, err := json.Marshal(map[string]any{
		"chatid": subject, "msgtype": "markdown", "chat_type": chatT,
		"markdown": map[string]string{"content": text},
	})
	if err != nil {
		return err
	}
	req.Body = body

	ack := make(chan aibotFrame, 1)
	w.pendingMu.Lock()
	w.pending[req.Headers.ReqID] = ack
	w.pendingMu.Unlock()
	defer func() {
		w.pendingMu.Lock()
		delete(w.pending, req.Headers.ReqID)
		w.pendingMu.Unlock()
	}()

	w.writeMu.Lock()
	conn := w.activeConn()
	if conn == nil {
		w.writeMu.Unlock()
		return fmt.Errorf("企微智能机器人通道未连接（连接已断开）")
	}
	werr := conn.WriteJSON(req)
	w.writeMu.Unlock()
	if werr != nil {
		return fmt.Errorf("企微智能机器人回投发送失败: %w", werr)
	}
	select {
	case resp := <-ack:
		if resp.ErrCode != 0 {
			return fmt.Errorf("企微智能机器人回投被拒: errcode=%d msg=%s", resp.ErrCode, resp.ErrMsg)
		}
		return nil
	case <-time.After(15 * time.Second):
		return fmt.Errorf("企微智能机器人回投应答超时（15s）")
	}
}

// resolvePending 回投应答匹配（reqID → 槽）。
func (w *WecomAibotChannel) resolvePending(f aibotFrame) {
	w.pendingMu.Lock()
	ch, ok := w.pending[f.Headers.ReqID]
	w.pendingMu.Unlock()
	if ok {
		select {
		case ch <- f:
		default:
		}
	}
}

// writeFrame 帧写出（写协程互斥）。
func (w *WecomAibotChannel) writeFrame(conn *websocket.Conn, f aibotFrame) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return conn.WriteJSON(f)
}

// activeConn 当前连接快照（Send 写侧用；连接态随 runSession 生命周期）。
func (w *WecomAibotChannel) activeConn() *websocket.Conn {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	return w.conn
}
