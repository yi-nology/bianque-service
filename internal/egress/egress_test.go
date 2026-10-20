package egress

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// newLocalServer 起一个本机假服务器（httptest 监听 127.0.0.1）。
//
// 它是本包测试的**主对手**：拨号层守卫按放行面拒回环，而 httptest 恰好跑在
// 回环上——于是「守卫接上了没有」这件事在测试里立刻可见，而不是等到生产
// 被误伤才发现。
func newLocalServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// get 用给定客户端打一次请求，返回是否成功与错误文本。
func get(t *testing.T, c *http.Client, url string) (bool, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK, fmt.Sprintf("HTTP %d", resp.StatusCode)
}

// TestDialGuardBlocksLoopbackOnCallbackFace 回调面在拨号层必须拒回环。
//
// 这条钉的是 issue #6 的要害：写面按 URL 判、拨号层按连接判，两层之间隔着一次
// DNS 解析——权威 DNS 在这中间改口，攻击者就能把请求引到 127.0.0.1。
// 拨号层不拒，就等于**写面拒了、拨号层没拒**（分层放行的安全那一侧被破）。
//
// 回环在「回调面」上必须拒：回调目标是外部系统，不是本机。
func TestDialGuardBlocksLoopbackOnCallbackFace(t *testing.T) {
	srv := newLocalServer(t)
	c := Callback.MustClient(&http.Client{Timeout: 3 * time.Second})
	ok, msg := get(t, c, srv.URL)
	if ok {
		t.Fatalf("回调面必须在拨号层拒回环（写面拒了、拨号层没拒 = 分层放行），实得 %q", msg)
	}
}

// TestDialGuardAllowsLoopbackOnProbeFace 探测面在拨号层放行回环。
//
// 与上一条成对：探测内网自建服务（含本机）正是本能力的目的。
// 只有「放开绿」没有「收紧红」的用例等于没钉住——两条必须都在。
func TestDialGuardAllowsLoopbackOnProbeFace(t *testing.T) {
	srv := newLocalServer(t)
	c := Probe.MustClient(&http.Client{Timeout: 3 * time.Second})
	ok, msg := get(t, c, srv.URL)
	if !ok {
		t.Fatalf("探测面必须在拨号层放行回环（探测本机自建服务是本能力的目的），实得 %q", msg)
	}
}

// TestBothLayersAgreePerFace 每一面里，写面与拨号层对同一目标的判定必须一致。
//
// 这是本包存在的**全部理由**的可执行版本：两层若各判一套，就会出现
// 「配置明明允许内网，调用却失败」（假红）或「写面拒了、拨号层放行」（安全问题）。
//
// 判据不是「两层都拒」或「两层都放行」——那太弱；判据是**同一个 URL 在两层的
// 结论相同**：写面拒 → 拨号层也拒；写面放 → 拨号层也放。
func TestBothLayersAgreePerFace(t *testing.T) {
	srv := newLocalServer(t)
	cases := []struct {
		name   string
		policy Policy
	}{
		{"回调面", Callback},
		{"探测面", Probe},
		{"搜索面", Search},
		{"工单面（回环关）", Ticket(false)},
		{"工单面（回环开）", Ticket(true)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkOK := tc.policy.Check(srv.URL) == nil
			dialOK, _ := get(t, tc.policy.MustClient(&http.Client{Timeout: 3 * time.Second}), srv.URL)
			if checkOK != dialOK {
				t.Fatalf("写面与拨号层判定不一致：写面=%v 拨号层=%v（两层共用同一份放行面才可能一致）", checkOK, dialOK)
			}
		})
	}
}

// TestTicketFaceFollowsConfig 工单面的回环位跟随配置开关。
//
// 两条方向都要钉：关 → 两层都拒；开 → 两层都放行。
// 方向反了的后果是反的：拨号层比写面宽 = 安全那一侧被破；比写面窄 = 假红。
func TestTicketFaceFollowsConfig(t *testing.T) {
	srv := newLocalServer(t)
	off := Ticket(false)
	if err := off.Check(srv.URL); err == nil {
		t.Fatal("工单面（回环关）写面必须拒回环")
	}
	if ok, _ := get(t, off.MustClient(&http.Client{Timeout: 3 * time.Second}), srv.URL); ok {
		t.Fatal("工单面（回环关）拨号层必须拒回环")
	}
	on := Ticket(true)
	if err := on.Check(srv.URL); err != nil {
		t.Fatalf("工单面（回环开）写面必须放行: %v", err)
	}
	if ok, msg := get(t, on.MustClient(&http.Client{Timeout: 3 * time.Second}), srv.URL); !ok {
		t.Fatalf("工单面（回环开）拨号层必须放行: %s", msg)
	}
}

// TestClientRejectsCustomRoundTripper 自定义 RoundTripper 挂不上守卫 → 必须报错。
//
// 拨号发生在传输层内部，自定义 RoundTripper 意味着守卫无处可挂。此时
// **悄悄放行**是最坏的失败形态：「守卫看起来接上了，实际没接」——
// 维护者会以为防线在。所以必须响亮失败。
func TestClientRejectsCustomRoundTripper(t *testing.T) {
	base := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("不应被调用")
	})}
	if _, err := Callback.Client(base); err == nil {
		t.Fatal("自定义 RoundTripper 必须报错（守卫挂不上时不得悄悄放行）")
	}
}

// TestMustClientPanicsOnCustomRoundTripper MustClient 在守卫挂不上时 panic。
//
// panic 的失败形态是「进程起不来」；悄悄放行的失败形态是「防线看着在、实际不在」——
// 后者更贵，所以选响的那一种。
func TestMustClientPanicsOnCustomRoundTripper(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustClient 在守卫挂不上时必须 panic")
		}
	}()
	base := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("不应被调用")
	})}
	_ = Callback.MustClient(base)
}

// roundTripperFunc 把函数适配成 http.RoundTripper。
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
