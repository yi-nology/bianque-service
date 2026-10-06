// qq.go — QQ 开放平台机器人通道（批次一百四十三，IM 通道广度对标 OpenOcta qq 通
// 道）：群/单聊 AT 消息经官方 WS 网关（wss）长连接投递——「出站连接型」与飞书/钉钉
// 同形态（免公网回调面）。回投走 v2 群/单聊消息 API 的**被动回复**语义（带最近入站
// msg_id + msg_seq 递增；QQ 群/单聊无 webhook 形态，主动消息需平台额度）。
//
// 网关循环手写（gorilla/websocket）而非官方 botgo SDK 会话管理：其 ws 管理器面向
// 频道 intents，群/单聊（C2C_GROUP_AT_MESSAGES=1<<25）不在覆盖面——OpenOcta qq 通
// 道同款实证。零新增依赖（gorilla/websocket 随 lark SDK 钉版已在图谱）；token/网关/
// API 三端点包级变量缝合，单测假端点/假网关全链覆盖（超越飞书/钉钉的探活+解析两层）。
//
// 凭证：QQ 开放平台机器人 AppID/AppSecret 双字段（lark 凭证 defs 同构）。
//
// 已知边界（v1 如实声明）：①群/单聊回投受 QQ 被动窗口限制（msg_id 时效约 5 分钟，
// 同 id 上限 5 条）——诊断超窗时 QQ 侧拒收、错误显形（回环/飞书无此约束）；文本
// 1500 字截断。②同 AppID 网关单连接互踢：多副本部署时长连接恰落一个副本（入站
// 自洽），其他副本回投因无 msg_id 记忆显形失败——钉钉 sessionWebhook 记忆同款边界。
// ③频道（guild）AT 消息不接：扁鹊 IM 平面是 chat 形态，频道回投需第三种 chatType
// 贯穿全平面，无场景不扩。
package im

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// 测试缝合点（dingtalkTokenURL 同纪律）：单测换假端点/假网关。
var (
	qqTokenURL = "https://bots.qq.com/app/getAppAccessToken" // app access token
	qqAPIBase  = "https://api.sgroup.qq.com"                 // v2 消息 API + /gateway
)

// QQProbe 凭证探活：拿一次 app access token（TestChannel 管理面 + Start 前置快速失败）。
func QQProbe(appID, appSecret string) error {
	if appID == "" || appSecret == "" {
		return fmt.Errorf("凭证缺失（app_id/app_secret 为空）")
	}
	if _, err := qqFetchToken(appID, appSecret); err != nil {
		return err
	}
	return nil
}

// qqFetchToken 换取 app access token（POST getAppAccessToken → {access_token,expires_in}）。
func qqFetchToken(appID, appSecret string) (string, error) {
	body := fmt.Sprintf(`{"appId":%q,"clientSecret":%q}`, appID, appSecret)
	hc := &http.Client{Timeout: 10 * time.Second}
	resp, err := hc.Post(qqTokenURL, "application/json", strings.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("QQ 开放平台不可达: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", fmt.Errorf("QQ 响应读取失败: %w", err)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		Code        int    `json:"code"`
		Message     string `json:"message"`
	}
	_ = json.Unmarshal(raw, &out) // 成功形态无 code 字段；失败形态解析出 code/message
	if out.AccessToken == "" {
		if out.Code != 0 || out.Message != "" {
			return "", fmt.Errorf("QQ 凭证被拒: code=%d msg=%s", out.Code, out.Message)
		}
		return "", fmt.Errorf("QQ 凭证被拒（HTTP %d）", resp.StatusCode)
	}
	return out.AccessToken, nil
}

// QQChannel QQ 开放平台机器人通道实现。
type QQChannel struct {
	id, appID, appSecret string

	// token 缓存（并发回投单飞；失败即重取）。
	tokMu    sync.Mutex
	token    string
	tokenExp time.Time

	stateMu   sync.Mutex
	connected bool
	sessionID string // 网关会话（断链 RESUME 续约；INVALID_SESSION 弃约改 Identify）
	lastSeq   uint32

	writeMu sync.Mutex // 单连接只允许一个写协程：心跳协程与 op1 立答经此串行

	msgMu   sync.Mutex
	lastMsg map[string]string // subject → 最近入站 msg_id（被动回投引用）
	msgSeq  map[string]int    // msg_id → 已用 seq（同 id 被动回复递增）

	directDial string // 非空=跳过 /gateway 直连此 URL（单测假网关注入）
}

// NewQQChannel 构造。
func NewQQChannel(id, appID, appSecret string) *QQChannel {
	return &QQChannel{
		id: id, appID: appID, appSecret: appSecret,
		lastMsg: map[string]string{}, msgSeq: map[string]int{},
	}
}

func (q *QQChannel) ID() string   { return q.id }
func (q *QQChannel) Kind() string { return "qq" }

// Connected 网关握手完成（READY/RESUMED 后真值；断链即假——管理面运行态口径）。
func (q *QQChannel) Connected() bool {
	q.stateMu.Lock()
	defer q.stateMu.Unlock()
	return q.connected
}

// Start 阻塞运行网关长连接（ctx 取消退出）：凭证探活先行显形 → 断链退避重连
// （1s 倍增至 60s，会话存活则 RESUME 续约）。运行期异常内部消化（与飞书/钉钉 SDK
// 内置重连同语义——Start 返回错误即终态失败，条目不再拉起）。
func (q *QQChannel) Start(ctx context.Context, handler func(InboundMessage)) error {
	if err := QQProbe(q.appID, q.appSecret); err != nil {
		return fmt.Errorf("通道 %s 凭证探活失败: %w", q.id, err)
	}
	delay := time.Second
	for {
		runErr := q.runSession(ctx, handler)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		q.stateMu.Lock()
		q.connected = false
		q.stateMu.Unlock()
		fmt.Printf("[im] qq 通道 %s 断链重连（%v 后）: %v\n", q.id, delay, runErr) // stderr 语义
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
		if delay > 60*time.Second {
			delay = 60 * time.Second
		}
	}
}

// runSession 一次网关会话全生命周期：token → /gateway → 拨号 → Hello →
// Identify/Resume → READY → 收发循环（心跳协程 + 读超时看门狗）。返回即断链。
func (q *QQChannel) runSession(ctx context.Context, handler func(InboundMessage)) error {
	token, err := q.cachedToken()
	if err != nil {
		return err
	}
	gwURL := q.directDial
	if gwURL == "" {
		if gwURL, err = q.fetchGateway(token); err != nil {
			return err
		}
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, gwURL, nil)
	if err != nil {
		return fmt.Errorf("网关拨号失败: %w", err)
	}
	defer conn.Close() //nolint:errcheck // 断链关闭，读侧已持有真实错误

	// ctx 取消立即砸连接解除读阻塞（Read 无 ctx 形态；Close 幂等安全）。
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

	// Hello（op10）→ Identify（首次）或 Resume（续约会话）。
	hb, err := q.handshake(conn, token)
	if err != nil {
		return err
	}

	// 心跳协程（写侧与 op1 立答经 writeMu 串行；写失败=断链，cancel 收敛）。
	tick := time.NewTicker(hb)
	defer tick.Stop()
	go func() {
		for {
			select {
			case <-sessCtx.Done():
				return
			case <-tick.C:
				if err := q.writeOp(conn, 1, q.seq()); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// 读超时看门狗：2.5 拍无任何下行（心跳 ACK/事件）判僵死断链——QQ 无 ws 层
	// ping/pong，ACK 缺失即连接僵尸的唯一信号。
	for {
		_ = conn.SetReadDeadline(time.Now().Add(5 * hb / 2))
		var p qqWSPayload
		if err := conn.ReadJSON(&p); err != nil {
			return fmt.Errorf("网关读断: %w", err)
		}
		if p.S > 0 {
			q.stateMu.Lock()
			q.lastSeq = p.S
			q.stateMu.Unlock()
		}
		switch p.Op {
		case 11: // Heartbeat ACK
		case 1: // 服务端索心跳：立即补拍
			_ = q.writeOp(conn, 1, q.seq())
		case 7: // 服务端要求重连（劣化/迁移）
			return fmt.Errorf("网关要求重连（op7）")
		case 0:
			if q.dispatch(p.T, p.D, handler) {
				return fmt.Errorf("网关会话失效（INVALID_SESSION）")
			}
		}
		if err := sessCtx.Err(); err != nil {
			return err
		}
	}
}

// handshake 读 Hello 并发 Identify/Resume，返回服务端心跳拍。
func (q *QQChannel) handshake(conn *websocket.Conn, token string) (time.Duration, error) {
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	var p qqWSPayload
	if err := conn.ReadJSON(&p); err != nil {
		return 0, fmt.Errorf("读 Hello 失败: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	if p.Op != 10 {
		return 0, fmt.Errorf("期望 Hello（op10）实得 op=%d", p.Op)
	}
	var hello struct {
		HeartbeatInterval int `json:"heartbeat_interval"`
	}
	_ = json.Unmarshal(p.D, &hello)
	hb := time.Duration(hello.HeartbeatInterval) * time.Millisecond
	if hb <= 0 {
		hb = 30 * time.Second
	}
	q.stateMu.Lock()
	sessionID, seq := q.sessionID, q.lastSeq
	q.stateMu.Unlock()
	if sessionID != "" {
		if err := q.writeOp(conn, 6, map[string]any{
			"token": "QQBot " + token, "session_id": sessionID, "seq": seq,
		}); err != nil {
			return 0, fmt.Errorf("发送 Resume 失败: %w", err)
		}
		return hb, nil
	}
	if err := q.writeOp(conn, 2, map[string]any{
		"token": "QQBot " + token, "intents": 1 << 25, "shard": []int{0, 1},
	}); err != nil {
		return 0, fmt.Errorf("发送 Identify 失败: %w", err)
	}
	return hb, nil
}

// qqWSPayload 网关帧（QQ 官方协议 op/s/t/d）。
type qqWSPayload struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  uint32          `json:"s"`
	T  string          `json:"t"`
}

// dispatch op0 事件分发；返回 true=INVALID_SESSION（Resume 被拒，外层弃会话改 Identify）。
func (q *QQChannel) dispatch(eventType string, data json.RawMessage, handler func(InboundMessage)) bool {
	switch eventType {
	case "READY":
		var d struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(data, &d); err == nil && d.SessionID != "" {
			q.stateMu.Lock()
			q.sessionID = d.SessionID
			q.connected = true
			q.stateMu.Unlock()
		}
	case "RESUMED":
		q.stateMu.Lock()
		q.connected = true
		q.stateMu.Unlock()
	case "INVALID_SESSION":
		q.stateMu.Lock()
		q.sessionID = "" // 弃会话：下轮改走 Identify
		q.connected = false
		q.stateMu.Unlock()
		return true
	case "C2C_MESSAGE_CREATE":
		var ev struct {
			ID      string `json:"id"`
			Content string `json:"content"`
			Author  struct {
				UserOpenID string `json:"user_openid"`
			} `json:"author"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false
		}
		if msg := q.inbound("p2p", ev.Author.UserOpenID, "", ev.ID, ev.Content); msg != nil {
			handler(*msg)
		}
	case "GROUP_AT_MESSAGE_CREATE":
		var ev struct {
			ID      string `json:"id"`
			Content string `json:"content"`
			Author  struct {
				MemberOpenID string `json:"member_openid"`
			} `json:"author"`
			GroupOpenID string `json:"group_openid"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false
		}
		if msg := q.inbound("group", ev.GroupOpenID, ev.Author.MemberOpenID, ev.ID, ev.Content); msg != nil {
			handler(*msg)
		}
	}
	return false
}

// inbound 事件 → 统一入站模型 + 被动回投引用记忆。空文本忽略（纯图/纯 @ 无正文）。
func (q *QQChannel) inbound(chatType, subject, sender, msgID, content string) *InboundMessage {
	if subject == "" || msgID == "" {
		return nil
	}
	text := strings.TrimSpace(content)
	q.msgMu.Lock()
	q.lastMsg[subject] = msgID
	q.msgMu.Unlock()
	if text == "" {
		return nil
	}
	return &InboundMessage{
		Channel: q.id, // 平面路由键（缺省空串会被 channel() 判 nil 静默丢消息，实弹审查在案）
		Kind:    "qq", Subject: subject, ChatType: chatType,
		Sender: sender, Text: text, MsgID: msgID,
	}
}

// Send 被动回投：v2 群/单聊消息 API + 最近入站 msg_id 引用 + msg_seq 递增（同 id
// 上限 5 条、约 5 分钟时效——超窗 QQ 侧拒收错误显形）。无引用记忆=显形错误（重启
// 后该 subject 需新消息刷新；多副本非连接副本恒显形——见包注释边界②）。
func (q *QQChannel) Send(subject, chatType, text string) error {
	if text == "" {
		return nil
	}
	q.msgMu.Lock()
	msgID := q.lastMsg[subject]
	seq := 0
	if msgID != "" {
		q.msgSeq[msgID]++
		seq = q.msgSeq[msgID]
	}
	q.msgMu.Unlock()
	if msgID == "" {
		return fmt.Errorf("QQ 回投缺被动引用（subject %s 无近期入站消息；QQ 群/单聊须在收到消息后限时被动回复）", subject)
	}
	token, err := q.cachedToken()
	if err != nil {
		return err
	}
	path := "/v2/users/" + subject + "/messages" // 单聊
	if chatType == "group" {
		path = "/v2/groups/" + subject + "/messages"
	}
	body, err := json.Marshal(map[string]any{
		"content": truncateRunes(text, 1500), "msg_type": 0, "msg_id": msgID, "msg_seq": seq,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, qqAPIBase+path, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "QQBot "+token)
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("QQ 回投不可达: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var out struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &out)
		return fmt.Errorf("QQ 回投失败（HTTP %d）: code=%d msg=%s", resp.StatusCode, out.Code, out.Message)
	}
	return nil
}

// cachedToken 进程内 token 缓存（按官方 expires_in 上限 2h 缓存、留 60s 刷新窗；
// 失败即重取）。
func (q *QQChannel) cachedToken() (string, error) {
	q.tokMu.Lock()
	defer q.tokMu.Unlock()
	if q.token != "" && time.Now().Before(q.tokenExp) {
		return q.token, nil
	}
	tk, err := qqFetchToken(q.appID, q.appSecret)
	if err != nil {
		return "", err
	}
	q.token = tk
	q.tokenExp = time.Now().Add(2*time.Hour - 60*time.Second)
	return tk, nil
}

// fetchGateway 拿网关 wss URL（GET /gateway，鉴权同消息 API）。
func (q *QQChannel) fetchGateway(token string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, qqAPIBase+"/gateway", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "QQBot "+token)
	hc := &http.Client{Timeout: 10 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("QQ 网关地址不可达: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.URL == "" {
		return "", fmt.Errorf("QQ 网关地址非法（HTTP %d）", resp.StatusCode)
	}
	return out.URL, nil
}

// writeOp 帧写出（单连接写协程互斥：心跳协程/op1 立答/握手期串行）。
func (q *QQChannel) writeOp(conn *websocket.Conn, op int, d any) error {
	q.writeMu.Lock()
	defer q.writeMu.Unlock()
	return conn.WriteJSON(struct {
		Op int `json:"op"`
		D  any `json:"d"`
	}{Op: op, D: d})
}

// seq 当前收序号（心跳载荷）。
func (q *QQChannel) seq() uint32 {
	q.stateMu.Lock()
	defer q.stateMu.Unlock()
	return q.lastSeq
}

// qqTruncSuffix 截断尾注（Send 与单测共用单源）。
const qqTruncSuffix = "…（内容过长已截断）"

// truncateRunes rune 安全截断（QQ 文本消息上限口径 1500 字）。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + qqTruncSuffix
}
