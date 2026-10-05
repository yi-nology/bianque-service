// Resync 动态生命周期单测（批次九十三）：期望态对账的增/停/改重启/失败显形/
// fixed 不可摘。fake 通道 Start 阻塞到 ctx 取消——启停判定看实例代际与运行态。
package im

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// rsysChannel 可数代际的假通道：每实例记 created 代数；fail=true 时 Start 立即报错。
type rsysChannel struct {
	id    string
	gen   *int
	mu    *sync.Mutex
	fail  bool
	block chan struct{} // 非 nil 时 Start 阻塞到关闭（模拟长连接）
}

func (c *rsysChannel) ID() string                { return c.id }
func (c *rsysChannel) Kind() string              { return "rsys" }
func (c *rsysChannel) Connected() bool           { return true }
func (c *rsysChannel) Send(_, _, _ string) error { return nil }
func (c *rsysChannel) Start(ctx context.Context, _ func(InboundMessage)) error {
	if c.mu != nil && c.gen != nil {
		c.mu.Lock()
		*c.gen++
		c.mu.Unlock()
	}
	if c.fail {
		return errors.New("凭证探活失败（测试注入）")
	}
	if c.block != nil {
		<-c.block
	}
	<-ctx.Done()
	return ctx.Err()
}

func newRsysManager() (*Manager, *int, *sync.Mutex) {
	m := NewManager(nil, nil)
	gen := new(int)
	return m, gen, &sync.Mutex{}
}

func waitCond(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("条件等待超时")
}

// genOf 代际锁读（Start 协程锁写 *gen——race 干净口径）。
func genOf(mu *sync.Mutex, gen *int) int {
	mu.Lock()
	defer mu.Unlock()
	return *gen
}

func statusOf(m *Manager, id string) *ChannelStatus {
	for _, s := range m.Statuses() {
		if s.ID == id {
			st := s
			return &st
		}
	}
	return nil
}

func TestResyncAddStartAndRemove(t *testing.T) {
	m, gen, mu := newRsysManager()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Resync(ctx, []ChannelSpec{{ID: "ch-a", Kind: "rsys", NewChannel: func() Channel {
		return &rsysChannel{id: "ch-a", gen: gen, mu: mu}
	}, Rev: 1}})
	waitCond(t, 2*time.Second, func() bool { return genOf(mu, gen) == 1 })
	if st := statusOf(m, "ch-a"); st == nil || !st.Running {
		t.Fatalf("通道应在跑: %+v", st)
	}
	// 摘除：期望集空 → cancel 生效，条目消失
	m.Resync(ctx, nil)
	waitCond(t, 2*time.Second, func() bool { return statusOf(m, "ch-a") == nil })
}

func TestResyncChangeRestartsInstance(t *testing.T) {
	m, gen, mu := newRsysManager()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mk := func(rev int64) []ChannelSpec {
		return []ChannelSpec{{ID: "ch-a", Kind: "rsys", Defaults: ChannelDefaults{Host: "h"}, NewChannel: func() Channel {
			return &rsysChannel{id: "ch-a", gen: gen, mu: mu}
		}, Rev: rev}}
	}
	m.Resync(ctx, mk(1))
	waitCond(t, 2*time.Second, func() bool { return genOf(mu, gen) == 1 })
	m.Resync(ctx, mk(2)) // Rev 变 → 重启（新实例代际 +1）
	waitCond(t, 2*time.Second, func() bool { return genOf(mu, gen) == 2 })
	// 同 spec 重复对账：不重启（幂等）
	m.Resync(ctx, mk(2))
	time.Sleep(100 * time.Millisecond)
	if g := genOf(mu, gen); g != 2 {
		t.Fatalf("同 spec 重复对账不应重启，实得 %d 代", g)
	}
}

func TestResyncStartFailureSurfaces(t *testing.T) {
	m, _, _ := newRsysManager()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Resync(ctx, []ChannelSpec{{ID: "bad", Kind: "rsys", NewChannel: func() Channel {
		return &rsysChannel{id: "bad", fail: true}
	}, Rev: 1}})
	waitCond(t, 2*time.Second, func() bool {
		st := statusOf(m, "bad")
		return st != nil && st.Error != "" && !st.Running
	})
	// 同槽位好通道不受坏通道影响
	m.Resync(ctx, []ChannelSpec{
		{ID: "bad", Kind: "rsys", NewChannel: func() Channel { return &rsysChannel{id: "bad", fail: true} }, Rev: 1},
		{ID: "good", Kind: "rsys", NewChannel: func() Channel { return &rsysChannel{id: "good"} }, Rev: 1},
	})
	waitCond(t, 2*time.Second, func() bool {
		st := statusOf(m, "good")
		return st != nil && st.Running && st.Error == ""
	})
}

func TestResyncFixedEntryUntouchable(t *testing.T) {
	m, _, _ := newRsysManager()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lb := &LoopbackChannel{}
	m.Register(lb, ChannelDefaults{Entry: "incident"})
	m.Resync(ctx, nil) // 空期望集不得摘掉 fixed
	st := statusOf(m, lb.ID())
	if st == nil || !st.Fixed {
		t.Fatalf("fixed 条目被 Resync 摘除: %+v", st)
	}
}

func TestLarkProbeAgainstFakeEndpoint(t *testing.T) {
	old := larkTokenURL
	defer func() { larkTokenURL = old }()
	larkTokenURL = newFakeLarkToken(t, `{"code":99991663,"msg":"invalid app_id"}`)
	if err := LarkProbe("cli-x", "sec"); err == nil || !strings.Contains(err.Error(), "99991663") {
		t.Fatalf("坏凭证应报 code，实得 %v", err)
	}
	larkTokenURL = newFakeLarkToken(t, `{"code":0,"app_access_token":"t"}`)
	if err := LarkProbe("cli-x", "sec"); err != nil {
		t.Fatalf("好凭证不应报错: %v", err)
	}
	if err := LarkProbe("", ""); err == nil {
		t.Fatal("空凭证应报缺失")
	}
}

// newFakeLarkToken 假飞书 token 端点（固定响应体），返回可设的 larkTokenURL。
func newFakeLarkToken(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
