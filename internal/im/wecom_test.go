package im

// wecom 通道单测（批次一百零一）：加解密回环/验签/解析/同步回复派发/URL 验证/
// Send 应用消息（httptest 假端点，qyapi 硬编码无法离线复现——与飞书探活同策略）。

import (
	"context"
	"crypto/aes"
	"sort"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testAESKey = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

func newWecomFixture(t *testing.T) *WecomChannel {
	t.Helper()
	w := NewWecomChannel("wecom-1", "test-token", testAESKey, "corp-x", "secret-x", "1000002")
	if len(w.aesKey) != 32 {
		t.Fatalf("AES key 解码应 32B，得 %d", len(w.aesKey))
	}
	return w
}

func wecomTestEncrypt(t *testing.T, key []byte, msg, receiveid string) string {
	t.Helper()
	random := make([]byte, 16)
	lenBytes := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBytes, uint32(len(msg)))
	plain := append(append(random, lenBytes...), []byte(msg)...)
	pad := 32 - len(plain)%32
	for i := 0; i < pad; i++ {
		plain = append(plain, byte(pad))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	ct := make([]byte, len(plain))
	encB := cipher.NewCBCEncrypter(block, key[:16])
	encB.CryptBlocks(ct, plain)
	return base64.StdEncoding.EncodeToString(ct)
}

func wecomTestSig(parts ...string) string {
	sort.Strings(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	return fmt.Sprintf("%x", sum)
}

func TestWecomCryptoRoundtrip(t *testing.T) {
	w := newWecomFixture(t)
	const ts, nonce = "1700000000", "n-1"
	enc, sig, err := w.Encrypt(`{"x":1}`, "corp-x", ts, nonce)
	if err != nil {
		t.Fatal(err)
	}
	if !w.VerifySignature(ts, nonce, enc, sig) {
		t.Fatal("加密体签名应自洽")
	}
	msg, receiveid, err := w.Decrypt(enc)
	if err != nil || msg != `{"x":1}` || receiveid != "corp-x" {
		t.Fatalf("回环失败: msg=%s receiveid=%s err=%v", msg, receiveid, err)
	}
	if w.VerifySignature(ts, nonce, enc, "bad") {
		t.Fatal("坏签名应不通过")
	}
}

func TestWecomParseMessage(t *testing.T) {
	payloadJSON := `{"msgid":"m-1","msgtype":"text","chattype":"single",` +
		`"from":{"userid":"user-7"},"text":{"content":" 排查负载 "}}`
	msg := ParseWecomMessage(payloadJSON)
	if msg == nil {
		t.Fatal("应解析出消息")
	}
	if msg.Subject != "user-7" || msg.ChatType != "p2p" || msg.Text != "排查负载" || msg.Kind != "wecom" {
		t.Fatalf("解析形态错: %+v", msg)
	}
	if ParseWecomMessage(`{"msgid":"m","msgtype":"event"}`) != nil {
		t.Fatal("事件应忽略")
	}
}

func TestWecomHandleCallback(t *testing.T) {
	w := newWecomFixture(t)
	var got InboundMessage
	if err := w.Start(context.Background(), func(m InboundMessage) { got = m }); err != nil {
		t.Fatal(err)
	}
	if !w.Connected() {
		t.Fatal("handler 注册后应 Connected")
	}
	payloadJSON := `{"msgid":"m-2","msgtype":"text","chattype":"single",` +
		`"from":{"userid":"user-7"},"text":{"content":"回调探针"}}`
	const ts, nonce = "1700000001", "n-2"
	encrypt := wecomTestEncrypt(t, w.aesKey, payloadJSON, "")
	sig := wecomTestSig("test-token", ts, nonce, encrypt)
	enc, rsig, err := w.HandleCallback(context.Background(), sig, ts, nonce, encrypt)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "回调探针" || got.Channel != "wecom-1" {
		t.Fatalf("handler 未派发: %+v", got)
	}
	plain, _, err := w.Decrypt(enc)
	if err != nil || !strings.Contains(plain, "已收到") {
		t.Fatalf("同步回复解密失败: %.60s %v", plain, err)
	}
	_ = rsig
	if _, _, err := w.HandleCallback(context.Background(), "bad", ts, nonce, encrypt); err == nil {
		t.Fatal("坏签名应拒")
	}
}

func TestWecomVerifyURL(t *testing.T) {
	w := newWecomFixture(t)
	const echo = "echo-plaintext-123"
	const ts, nonce = "1700000002", "n-3"
	encrypt := wecomTestEncrypt(t, w.aesKey, echo, "")
	sig := wecomTestSig("test-token", ts, nonce, encrypt)
	plain, err := w.VerifyURL(sig, ts, nonce, encrypt)
	if err != nil || plain != echo {
		t.Fatalf("URL 验证失败: plain=%q err=%v", plain, err)
	}
}

func TestWecomSendAppMessage(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if r.URL.Path == "/cgi-bin/gettoken" {
			_, _ = fmt.Fprint(w, `{"errcode":0,"access_token":"at-1","expires_in":7200}`)
			return
		}
		buf := make([]byte, 1024)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		_, _ = fmt.Fprint(w, `{"errcode":0,"errmsg":"ok"}`)
	}))
	defer srv.Close()
	oldBase := wecomAPIBase
	wecomAPIBase = srv.URL
	defer func() { wecomAPIBase = oldBase }()

	w := newWecomFixture(t)
	if err := w.Send("user-7", "p2p", "诊断报告推送"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/cgi-bin/message/send" {
		t.Fatalf("应用消息路径错: %s", gotPath)
	}
	if !strings.Contains(gotBody, "user-7") || !strings.Contains(gotBody, "诊断报告推送") {
		t.Fatalf("推送体错: %s", gotBody)
	}
	// 二次调用走 access_token 缓存（仍成功）
	if err := w.Send("user-7", "p2p", "第二条"); err != nil {
		t.Fatalf("第二条: %v", err)
	}
}
