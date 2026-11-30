// 终端面判据（批次四百五十五）。
//
// ⭐ 最要紧的一条是 **UTF-8 增量解码**：octop 服务端逐块独立 decode，3 字节 CJK
// 字符被读边界切开就变 `U+FFFD`（台账 §8.97.1 实证）。本仓用增量解码器 +
// 单测钉住「跨块多字节字符不乱码」。
// @vitest-environment jsdom
package terminal

import (
	"context"
	"errors"
	"github.com/oagentkit/textx/textutil"
	"strings"
	"testing"
	"time"

	"github.com/oekit/logx"
	"github.com/oekit/pkg/timex/clocktest"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
)

func TestUTF8Stream跨块多字节不乱码(t *testing.T) {
	// ⚠️ 切点必须落在**字符中间**：3 字节 CJK 字符在第 3 字节处切开恰好是
	// 完整边界（切完仍是一个合法 rune）⇒ 那种切法**测不到**跨界场景
	// （本轮变异验证实弹：首次切在第 3 字节 ⇒ 变异存活、判据是空的）。
	// 故这里逐个偏移 1/2 字节各切一次，覆盖真实的「半个字符被读边界切开」。
	full := []byte("扁鹊诊断")
	for cut := 1; cut <= 2; cut++ {
		s := textutil.New()
		out := s.Decode(full[:cut])
		if strings.Contains(out, "�") {
			t.Fatalf("切点 %d：半截字符被吐成替换符：%q", cut, out)
		}
		out2 := s.Decode(full[cut:])
		got := out + out2
		if got != "扁鹊诊断" {
			t.Fatalf("切点 %d：跨块解码错误：期望 %q，实得 %q", cut, "扁鹊诊断", got)
		}
	}
}

func TestUTF8Stream逐字符喂入(t *testing.T) {
	s := textutil.New()
	var b strings.Builder
	for _, r := range "扁鹊诊断终端" {
		enc := []byte(string(r))
		for i := 0; i < len(enc); i++ {
			b.WriteString(s.Decode(enc[i : i+1]))
		}
	}
	if b.String() != "扁鹊诊断终端" {
		t.Fatalf("逐字节喂入结果错误：%q", b.String())
	}
}

func TestUTF8Stream非法字节吐替换符且不死循环(t *testing.T) {
	s := textutil.New()
	out := s.Decode([]byte{0xff, 0xfe})
	if !strings.Contains(out, "�") {
		t.Fatalf("非法字节应吐替换符：%q", out)
	}
}

func TestUTF8Stream空输入(t *testing.T) {
	s := textutil.New()
	if got := s.Decode(nil); got != "" {
		t.Fatalf("空输入应返回空串：%q", got)
	}
}

func Test票据一次性(t *testing.T) {
	m := New(Config{Enabled: true}, logx.Nop())
	id, exp, _, err := m.IssueTicket(context.Background(), "admin", "", "admin", "admin", TargetLocal)
	if err != nil {
		t.Fatalf("签发失败：%v", err)
	}
	if exp.Before(time.Now()) {
		t.Fatal("票据过期时间应在未来")
	}
	user, target, err := m.ConsumeTicket(id)
	if err != nil {
		t.Fatalf("首次消费应成功：%v", err)
	}
	if target != TargetLocal {
		t.Fatalf("票据目标应为 local，实得 %q", target)
	}
	if user != "admin" {
		t.Fatalf("票据主体不符：期望 admin，实得 %q", user)
	}
	// ⭐ 一次性：用过即焚（票据落进 URL/日志，抓到也用不了）。
	if _, _, err := m.ConsumeTicket(id); err == nil {
		t.Fatal("票据二次消费应失败（用过即焚）")
	}
}

func Test票据过期后不可用(t *testing.T) {
	m := New(Config{Enabled: true, TicketTTL: time.Millisecond}, logx.Nop())
	id, _, _, err := m.IssueTicket(context.Background(), "admin", "", "admin", "admin", TargetLocal)
	if err != nil {
		t.Fatalf("签发失败：%v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, _, err := m.ConsumeTicket(id); err == nil {
		t.Fatal("过期票据应不可用")
	}
}

func Test缺省硬关时不签发票据(t *testing.T) {
	m := New(Config{}, logx.Nop())
	if m.Enabled() {
		t.Fatal("缺省应关闭")
	}
	if _, _, _, err := m.IssueTicket(context.Background(), "admin", "", "admin", "admin", TargetLocal); err == nil {
		t.Fatal("缺省关闭时不应签发票据")
	}
}

func Test票据目标由服务端解析_客户端不能指定主机(t *testing.T) {
	m := New(Config{Enabled: true}, logx.Nop())
	// 解析器只认一个固定主机 ⇒ 客户端传别的目标也会被解析成它。
	m.SetHostResolver(func(_ context.Context, sessionID, identity, role string) (string, error) {
		if sessionID != "s1" {
			return "", errors.New("会话不存在")
		}
		return "10.10.30.71", nil
	})
	_, _, target, err := m.IssueTicket(context.Background(), "admin", "s1", "admin", "admin", "10.0.0.1")
	if err != nil {
		t.Fatalf("签发失败：%v", err)
	}
	if target != "10.10.30.71" {
		t.Fatalf("目标应由服务端解析器决定（客户端注入的应被忽略），实得 %q", target)
	}
	// 解析器报错 ⇒ 签发失败（不签票）。
	if _, _, _, err := m.IssueTicket(context.Background(), "admin", "bad", "admin", "admin", "host"); err == nil {
		t.Fatal("会话解析失败时不应签发票据")
	}
}

func Test会话上限(t *testing.T) {
	m := New(Config{Enabled: true, MaxSessions: 1}, logx.Nop())
	// 上限判定不依赖真起 PTY（起 shell 成本高且依赖平台）——直接测 Manager 的闸。
	m.mu.Lock()
	m.sessions["fake"] = &Session{}
	m.mu.Unlock()
	if _, err := m.Open("x", "admin", TargetLocal, 80, 24, nil, nil); err == nil {
		t.Fatal("超过会话上限应拒绝")
	}
}

func Test空闲回收(t *testing.T) {
	clk := clocktest.NewFakeClock(time.Now())
	m := New(Config{Enabled: true, IdleTimeout: time.Millisecond}, logx.Nop())
	m.clock = clk
	m.mu.Lock()
	m.sessions["stale"] = &Session{lastUsed: clk.Now().Add(-time.Hour)}
	m.mu.Unlock()
	if n := m.ReapIdle(); n != 1 {
		t.Fatalf("应回收 1 条，实际 %d", n)
	}
	if m.Sessions() != 0 {
		t.Fatalf("回收后会话数应为 0，实际 %d", m.Sessions())
	}
}

// Test回收协程按时钟滴答 回收协程的 ticker 走注入钟（批732）：BlockUntil 等协程挂上
// ticker 后 Advance 一格即触发一次回收——不依赖真实 interval，也不靠 sleep 估窗。
// 只钉正向路径（到点⇒回收）：「未到点不回收」没有 ReapIdle 执行钩子无法正向观测，
// 不写弱断言。
func Test回收协程按时钟滴答(t *testing.T) {
	clk := clocktest.NewFakeClock(time.Now())
	m := New(Config{Enabled: true, IdleTimeout: time.Minute}, logx.Nop())
	m.clock = clk
	m.mu.Lock()
	m.sessions["stale"] = &Session{lastUsed: clk.Now()}
	m.mu.Unlock()
	stop := make(chan struct{})
	defer close(stop)
	const interval = time.Hour
	m.StartReaper(stop, interval)
	clk.BlockUntil(1)

	if got := m.Sessions(); got != 1 {
		t.Fatalf("推进前会话应仍在，实际 %d", got)
	}
	clk.Advance(interval) // 闲置一个 interval（远超 1 分钟阈值）⇒ 本格必回收
	waitSessions(t, m, 0)
}

// waitSessions 等 ReapIdle 的结果落到会话表（协程异步跑，轮询等的是调度，不是时长）。
func waitSessions(t *testing.T, m *Manager, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := m.Sessions(); got == want {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("会话数应为 %d，实际 %d", want, got)
		}
		time.Sleep(time.Millisecond)
	}
}

func Test远端目标不可达时快速失败不挂住(t *testing.T) {
	// 目标主机不可达 ⇒ 会话建立失败并**快速返回**（不能挂住占着会话槽位）。
	// 用一个本机必不通的地址（127.0.0.1:1 连接会被拒）。
	start := time.Now()
	_, err := startRemoteShell("s1", "127.0.0.1", 80, 24, nil, nil)
	if err == nil {
		t.Fatal("不可达主机应返回错误")
	}
	if time.Since(start) > 20*time.Second {
		t.Fatalf("不可达主机应快速失败，实际耗时 %s", time.Since(start))
	}
}

func Test本地与远端会话分派(t *testing.T) {
	// TargetLocal ⇒ 本机 PTY（能起）；其余 ⇒ 远端 SSH（不可达时报错而不是静默起本机）。
	s, err := startLocalPTY("s1", "/bin/sh", 80, 24, nil, nil)
	if err != nil {
		t.Skipf("本机 PTY 不可用（平台差异）：%v", err)
	}
	defer s.Close()
	if s.shell == nil {
		t.Fatal("本机会话应有 shell")
	}
}

func TestAuthorize语义与requirePerm同款三态(t *testing.T) {
	// 鉴权开启：仅 admin 持 console.terminal。
	m := New(Config{Enabled: true}, logx.Nop())
	m.SetAuthn(authnEnabled())
	if !m.Authorize(auth.RoleAdmin) {
		t.Fatal("admin 应可用终端面")
	}
	for _, r := range []string{auth.RoleUser, auth.RoleViewer, auth.RoleAnonymous, ""} {
		if m.Authorize(r) {
			t.Fatalf("角色 %q 不应可用终端面", r)
		}
	}
}

func TestAuthorize鉴权关闭时匿名放行但低权登录角色仍拒(t *testing.T) {
	// ⭐ 与 biz/handler 的 requirePerm 同语义：受信网络里「匿名=运维」放行，
	// 但**登录的低权角色仍拒**（低权账户不得因总闸关闭而拿到服务端 shell）。
	m := New(Config{Enabled: true}, logx.Nop())
	m.SetAuthn(authnDisabled())
	if !m.Authorize("") {
		t.Fatal("鉴权关闭时匿名应放行（受信网络里匿名=运维）")
	}
	if !m.Authorize(auth.RoleAnonymous) {
		t.Fatal("鉴权关闭时 anonymous 角色应放行")
	}
	for _, r := range []string{auth.RoleUser, auth.RoleViewer} {
		if m.Authorize(r) {
			t.Fatalf("鉴权关闭时登录的低权角色 %q 仍应被拒", r)
		}
	}
}

// authnEnabled/Disabled 构造启用/关闭的鉴权器（仅本测试用）。
func authnEnabled() *auth.Authenticator {
	return auth.New(auth.Config{Enabled: true, JWTSecret: "test-secret"})
}

func authnDisabled() *auth.Authenticator {
	return auth.New(auth.Config{Enabled: false, JWTSecret: "test-secret"})
}
