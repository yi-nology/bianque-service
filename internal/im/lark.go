// lark.go — 飞书通道（批次八十二）：WS 长连接收消息 + im/v1 回投——「出站连接型」
// 首个真实通道（无公网回调/免证书免验签）。凭证经 env 引用展开（app_id_env/
// app_secret_env，不落配置文件）；依赖放行条件：v3.12.0 精确锁版 + gorilla/
// websocket v1.5.3 间接钉版（GO-2026-6278，上游声明 ≥v1.5.3 后可移除）。
package im

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkdispatcher "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

// LarkChannel 飞书通道实现。
type LarkChannel struct {
	id, appID, appSecret string
	client               *lark.Client
}

// NewLarkChannel 构造（凭证从 env 展开；缺失时 Start 显形失败，不静默）。
func NewLarkChannel(id, appIDEnv, appSecretEnv string) *LarkChannel {
	return &LarkChannel{id: id, appID: os.Getenv(appIDEnv), appSecret: os.Getenv(appSecretEnv)}
}

func (l *LarkChannel) ID() string   { return l.id }
func (l *LarkChannel) Kind() string { return "lark" }

func (l *LarkChannel) Connected() bool { return l.client != nil }

// Start 阻塞运行 WS 长连接（ctx 取消退出；SDK 内置自动重连与心跳）。
func (l *LarkChannel) Start(ctx context.Context, handler func(InboundMessage)) error {
	if l.appID == "" || l.appSecret == "" {
		return fmt.Errorf("飞书凭证缺失（app_id_env/app_secret_env 未展开，通道 %s）", l.id)
	}
	l.client = lark.NewClient(l.appID, l.appSecret, lark.WithHttpClient(&http.Client{Timeout: 30 * time.Second}))
	// 无超时的 DefaultClient 在网络黑洞下会卡死 Send → drain worker 永久阻塞、
	// 该绑定键后续消息无限堆积（审查 P1-5）——30s 足够覆盖飞书 API 往返。
	dispatcher := larkdispatcher.NewEventDispatcher("", "").
		OnP2MessageReceiveV1(func(_ context.Context, event *larkim.P2MessageReceiveV1) error {
			if msg := ParseLarkMessage(event); msg != nil {
				msg.Channel = l.ID() // 平面路由键（缺省空串会被 channel() 判 nil 静默丢消息，实弹审查在案）
				handler(*msg)
			}
			return nil
		})
	cli := larkws.NewClient(l.appID, l.appSecret, larkws.WithEventHandler(dispatcher))
	return cli.Start(ctx)
}

// mentionToken 飞书文本中的 @占位（@_user_1 形态）。
var mentionToken = regexp.MustCompile(`@_user_\d+`)

// ParseLarkMessage 事件 → 统一入站模型：仅收 text 消息（富媒体/系统消息忽略）；
// Subject=chat_id（私聊与群聊统一回投锚点）；@提及占位剥除。
func ParseLarkMessage(event *larkim.P2MessageReceiveV1) *InboundMessage {
	if event == nil || event.Event == nil || event.Event.Message == nil {
		return nil
	}
	m := event.Event.Message
	if m.MessageType == nil || *m.MessageType != "text" || m.Content == nil || m.ChatId == nil {
		return nil
	}
	var content struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(*m.Content), &content); err != nil {
		return nil
	}
	text := strings.TrimSpace(mentionToken.ReplaceAllString(content.Text, ""))
	if text == "" {
		return nil // 纯 @机器人 无正文：不惊动诊断
	}
	chatType := "p2p"
	if m.ChatType != nil && *m.ChatType == "group" {
		chatType = "group"
	}
	sender := ""
	if event.Event.Sender != nil && event.Event.Sender.SenderId != nil && event.Event.Sender.SenderId.OpenId != nil {
		sender = *event.Event.Sender.SenderId.OpenId
	}
	msgID := ""
	if m.MessageId != nil {
		msgID = *m.MessageId
	}
	return &InboundMessage{
		Channel: "", Kind: "lark", Subject: *m.ChatId, ChatType: chatType,
		Text: text, Sender: sender, MsgID: msgID,
	}
}

// Send 经 im/v1 以 chat_id 回投文本（markdown 消息体，飞书原生渲染）。
func (l *LarkChannel) Send(subject, chatType, text string) error {
	if l.client == nil {
		return fmt.Errorf("飞书通道未启动")
	}
	content, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType("chat_id").
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(subject).
			MsgType("text").
			Content(string(content)).
			Build()).
		Build()
	resp, err := l.client.Im.Message.Create(context.Background(), req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("飞书回投失败: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}
