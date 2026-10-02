package im

// 钉钉通道单测（批次九十九）：探活（假端点）/解析（单群判别+webhook 记忆）/回投
//（sessionWebhook 查表+错误信封）。WS 长连全链走回环/e2e（与飞书同策略）。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-dingtalk/dingtalk-stream-sdk-go/payload"
)

func TestDingTalkProbe(t *testing.T) {
	// 假端点发 accessToken
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"accessToken":"at-1","expireIn":7200}`))
	}))
	defer srv.Close()
	old := dingtalkTokenURL
	dingtalkTokenURL = srv.URL
	defer func() { dingtalkTokenURL = old }()

	if err := DingTalkProbe("k", "s"); err != nil {
		t.Fatalf("有效凭证应通过: %v", err)
	}
	if err := DingTalkProbe("", ""); err == nil {
		t.Fatal("缺凭证应拒")
	}
}

func TestParseDingTalkDataFrame(t *testing.T) {
	d := NewDingTalkChannel("dt-1", "k", "s")
	data := `{"conversationId":"cid-1","conversationType":"1","senderStaffId":"staff-9",` +
		`"senderNick":"张三","sessionWebhook":"https://oapi.dingtalk.com/robot/send?x=1",` +
		`"msgId":"m-1","msgType":"text","text":{"content":" 排查负载 "}}`
	df := &payload.DataFrame{Data: data}
	msg := d.parseDataFrame(df)
	if msg == nil {
		t.Fatal("应解析出消息")
	}
	if msg.Subject != "cid-1" || msg.ChatType != "p2p" || msg.Sender != "staff-9" ||
		msg.Text != "排查负载" || msg.Kind != "dingtalk" {
		t.Fatalf("解析形态错: %+v", msg)
	}
	// webhook 记忆刷新
	d.mu.Lock()
	hook := d.webhooks["cid-1"]
	d.mu.Unlock()
	if hook != "https://oapi.dingtalk.com/robot/send?x=1" {
		t.Fatalf("webhook 未记忆: %q", hook)
	}
	// 非文本忽略
	if d.parseDataFrame(&payload.DataFrame{Data: `{"conversationId":"c2","msgType":"picture"}`}) != nil {
		t.Fatal("非文本应忽略")
	}
}

func TestDingTalkSend(t *testing.T) {
	var gotPath string
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.String()
		buf := make([]byte, 512)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()

	d := NewDingTalkChannel("dt-1", "k", "s")
	// 无 webhook 记忆 → 显形错误
	if err := d.Send("cid-x", "p2p", "hi"); err == nil || !strings.Contains(err.Error(), "sessionWebhook") {
		t.Fatalf("无记忆应显形: %v", err)
	}
	d.webhooks["cid-x"] = srv.URL + "/send?x=1"
	if err := d.Send("cid-x", "p2p", "hi"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotPath, "/send") || !strings.Contains(gotBody, `"text"`) {
		t.Fatalf("回投形态错: %s %s", gotPath, gotBody)
	}
	// 钉钉错误码信封
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"errcode":310000,"errmsg":"sign not match"}`))
	}))
	defer errSrv.Close()
	d.webhooks["cid-y"] = errSrv.URL
	if err := d.Send("cid-y", "p2p", "hi"); err == nil || !strings.Contains(err.Error(), "310000") {
		t.Fatalf("错误码信封应显形: %v", err)
	}
}
