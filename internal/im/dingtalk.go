// dingtalk.go — 钉钉通道（批次九十九，PHASE4 G10 wecom/dingtalk 入站兑现第一站）：
// Stream 模式 WS 长连接（出站连接型，免公网回调——与飞书 WS 同形态），机器人消息经
// CALLBACK 订阅 topic /v1.0/im/bot/messages/get 投递；回投走消息自带的 sessionWebhook
// （钉钉机器人语义：每条入站消息携带过期前可用的回投 URL——通道内按 subject 记忆，
// 重启后等新消息刷新；群聊/单聊同路）。
//
// 依赖放行条件（飞书 v3.12.0 精确锁版同纪律）：dingtalk-stream-sdk-go v0.9.1 精确锁版。
// 凭证：企业内部应用 ClientId(appKey)/ClientSecret(appSecret) 双字段（lark 凭证 defs 同构）。
//
// 已知边界（v1 如实声明）：sessionWebhook 记忆为进程内 map——多副本部署下回投走各自
// 记忆（钉钉消息恰投到持 webhook 的副本，语义自洽）；SDK 硬编码官方网关，e2e 走
// 探活/解析/回投三层单测 + 回环通道全链（与飞书同策略）。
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

	"github.com/open-dingtalk/dingtalk-stream-sdk-go/client"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/payload"

	"github.com/gorilla/websocket"
)

// dingtalkTokenURL 钉钉企业内部应用 accessToken 端点（包级变量：测试换 httptest 假端点）。
var dingtalkTokenURL = "https://api.dingtalk.com/v1.0/oauth2/accessToken"

// DingTalkProbe 凭证探活：拿一次 appAccessToken（批次九十三通道 Start 前置快速失败
// +管理面 test 端点共用）。
func DingTalkProbe(clientID, clientSecret string) error {
	if clientID == "" || clientSecret == "" {
		return fmt.Errorf("凭证缺失（client_id/client_secret 为空）")
	}
	body := fmt.Sprintf(`{"appKey":%q,"appSecret":%q}`, clientID, clientSecret)
	hc := &http.Client{Timeout: 10 * time.Second}
	resp, err := hc.Post(dingtalkTokenURL, "application/json", strings.NewReader(body))
	if err != nil {
		return fmt.Errorf("钉钉不可达: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return fmt.Errorf("钉钉响应读取失败: %w", err)
	}
	var out struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.AccessToken == "" {
		return fmt.Errorf("钉钉凭证被拒（HTTP %d）", resp.StatusCode)
	}
	return nil
}

// DingTalkChannel 钉钉通道实现（Stream 模式）。
type DingTalkChannel struct {
	id, clientID, clientSecret string
	// webhooks subject → sessionWebhook（入站消息到达时刷新；回投查表）。
	mu       sync.Mutex
	webhooks map[string]string
	stream   *client.StreamClient
}

// NewDingTalkChannel 构造。
func NewDingTalkChannel(id, clientID, clientSecret string) *DingTalkChannel {
	return &DingTalkChannel{id: id, clientID: clientID, clientSecret: clientSecret,
		webhooks: map[string]string{}}
}

func (d *DingTalkChannel) ID() string   { return d.id }
func (d *DingTalkChannel) Kind() string { return "dingtalk" }

func (d *DingTalkChannel) Connected() bool { return d.stream != nil }

// dingtalkMessage 钉钉机器人消息 data 载荷（CALLBACK topic 投递形态）。
type dingtalkMessage struct {
	ConversationID   string `json:"conversationId"`
	ConversationType string `json:"conversationType"` // "1"=单聊 "2"=群聊
	SenderStaffID    string `json:"senderStaffId"`
	SenderNick       string `json:"senderNick"`
	SessionWebhook   string `json:"sessionWebhook"`
	MsgID            string `json:"msgId"`
	Text             struct {
		Content string `json:"content"`
	} `json:"text"`
	MsgType string `json:"msgType"`
}

// Start 阻塞运行 Stream 长连接（SDK 内置自动重连；探活先行显形凭证问题）。
func (d *DingTalkChannel) Start(ctx context.Context, handler func(InboundMessage)) error {
	if err := DingTalkProbe(d.clientID, d.clientSecret); err != nil {
		return fmt.Errorf("通道 %s 凭证探活失败: %w", d.id, err)
	}
	cli := client.NewStreamClient(
		client.WithAppCredential(client.NewAppCredentialConfig(d.clientID, d.clientSecret)),
		client.WithSubscription("CALLBACK", "/v1.0/im/bot/messages/get", func(_ context.Context, df *payload.DataFrame) (*payload.DataFrameResponse, error) {
			if msg := d.parseDataFrame(df); msg != nil {
				msg.Channel = d.ID() // 平面路由键（缺省空串会被 channel() 判 nil 静默丢消息）
				handler(*msg)
			}
			return &payload.DataFrameResponse{Headers: df.Headers}, nil
		}),
	)
	d.stream = cli
	return cli.Start(ctx)
}

// parseDataFrame SDK 帧 → 统一入站模型（text 消息；Subject=conversationId）。
// @提及占位剥除（钉钉群消息 text.content 首段 @机器人名）。
func (d *DingTalkChannel) parseDataFrame(df *payload.DataFrame) *InboundMessage {
	if df == nil {
		return nil
	}
	var m dingtalkMessage
	if err := json.Unmarshal([]byte(df.Data), &m); err != nil || m.ConversationID == "" {
		return nil
	}
	if m.MsgType != "text" || strings.TrimSpace(m.Text.Content) == "" {
		return nil // 富媒体/空文本忽略
	}
	chatType := "p2p"
	if m.ConversationType == "2" {
		chatType = "group"
	}
	d.mu.Lock()
	if m.SessionWebhook != "" {
		d.webhooks[m.ConversationID] = m.SessionWebhook
	}
	d.mu.Unlock()
	return &InboundMessage{
		Kind: "dingtalk", Subject: m.ConversationID, ChatType: chatType,
		Sender: m.SenderStaffID, Text: strings.TrimSpace(m.Text.Content), MsgID: m.MsgID,
	}
}

// Send 回投文本：查 subject 的 sessionWebhook 记忆（钉钉机器人回投语义）；无记忆=
// 需新消息刷新（重启后首次回投前的已知边界，错误显形）。
func (d *DingTalkChannel) Send(subject, chatType, text string) error {
	d.mu.Lock()
	hook := d.webhooks[subject]
	d.mu.Unlock()
	if hook == "" {
		return fmt.Errorf("钉钉回投缺 sessionWebhook（subject %s 无近期入站消息；发起新消息后重试）", subject)
	}
	body, err := json.Marshal(map[string]any{"msgtype": "text", "text": map[string]string{"content": text}})
	if err != nil {
		return err
	}
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Post(hook, "application/json", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return err
	}
	var out struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("钉钉回投响应非法（HTTP %d）", resp.StatusCode)
	}
	if out.ErrCode != 0 {
		return fmt.Errorf("钉钉回投失败: errcode=%d msg=%s", out.ErrCode, out.ErrMsg)
	}
	return nil
}

// 编译哨兵：websocket 引用防误删（SDK WS 升级复用 gorilla/websocket，间接钉版依据）。
var _ = websocket.Upgrader{}
