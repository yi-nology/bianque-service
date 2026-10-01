// 飞书通道解析单测（离线：事件结构体直构，不触网络）。
package im

import (
	"testing"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func sp(s string) *string { return &s }

func TestParseLarkMessage(t *testing.T) {
	ev := &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{
		Message: &larkim.EventMessage{
			MessageId: sp("om1"), ChatId: sp("oc1"), ChatType: sp("p2p"),
			MessageType: sp("text"), Content: sp(`{"text":"磁盘快满了帮我看看"}`),
		},
		Sender: &larkim.EventSender{SenderId: &larkim.UserId{OpenId: sp("ou1")}},
	}}
	m := (&LarkChannel{}).ParseLarkMessage(ev)
	if m == nil || m.Subject != "oc1" || m.ChatType != "p2p" || m.MsgID != "om1" ||
		m.Sender != "ou1" || m.Text != "磁盘快满了帮我看看" || m.Kind != "lark" {
		t.Fatalf("解析不符: %+v", m)
	}
}

func TestParseLarkMessageGroupMention(t *testing.T) {
	ev := &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{
		Message: &larkim.EventMessage{
			MessageId: sp("om2"), ChatId: sp("oc2"), ChatType: sp("group"),
			MessageType: sp("text"), Content: sp(`{"text":"@_user_1 负载怎么样"}`),
		},
	}}
	m := (&LarkChannel{}).ParseLarkMessage(ev)
	if m == nil || m.ChatType != "group" || m.Text != "负载怎么样" {
		t.Fatalf("群聊 @剥除不符: %+v", m)
	}
}

func TestParseLarkMessageSkipsNonText(t *testing.T) {
	ev := &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{
		Message: &larkim.EventMessage{ChatId: sp("oc3"), MessageType: sp("image"), Content: sp(`{}`)},
	}}
	if m := (&LarkChannel{}).ParseLarkMessage(ev); m != nil {
		t.Fatalf("富媒体应忽略: %+v", m)
	}
	// 纯 @无正文：忽略
	ev2 := &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{
		Message: &larkim.EventMessage{
			ChatId: sp("oc4"), ChatType: sp("group"), MessageType: sp("text"),
			Content: sp(`{"text":"@_user_1"}`),
		},
	}}
	if m := (&LarkChannel{}).ParseLarkMessage(ev2); m != nil {
		t.Fatalf("纯 @应忽略: %+v", m)
	}
}
