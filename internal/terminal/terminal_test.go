// 终端面判据（批次四百五十五）。
//
// ⭐ 最要紧的一条是 **UTF-8 增量解码**：octop 服务端逐块独立 decode，3 字节 CJK
// 字符被读边界切开就变 `U+FFFD`（台账 §8.97.1 实证）。本仓用增量解码器 +
// 单测钉住「跨块多字节字符不乱码」。
// @vitest-environment jsdom
package terminal

import (
	"strings"
	"testing"
	"time"

	"github.com/oekit/logx"
)

func TestUTF8Stream跨块多字节不乱码(t *testing.T) {
	// ⚠️ 切点必须落在**字符中间**：3 字节 CJK 字符在第 3 字节处切开恰好是
	// 完整边界（切完仍是一个合法 rune）⇒ 那种切法**测不到**跨界场景
	// （本轮变异验证实弹：首次切在第 3 字节 ⇒ 变异存活、判据是空的）。
	// 故这里逐个偏移 1/2 字节各切一次，覆盖真实的「半个字符被读边界切开」。
	full := []byte("扁鹊诊断")
	for cut := 1; cut <= 2; cut++ {
		var s utf8Stream
		out := s.decode(full[:cut])
		if strings.Contains(out, "�") {
			t.Fatalf("切点 %d：半截字符被吐成替换符：%q", cut, out)
		}
		out2 := s.decode(full[cut:])
		got := out + out2
		if got != "扁鹊诊断" {
			t.Fatalf("切点 %d：跨块解码错误：期望 %q，实得 %q", cut, "扁鹊诊断", got)
		}
	}
}

func TestUTF8Stream逐字符喂入(t *testing.T) {
	var s utf8Stream
	var b strings.Builder
	for _, r := range "扁鹊诊断终端" {
		enc := []byte(string(r))
		for i := 0; i < len(enc); i++ {
			b.WriteString(s.decode(enc[i : i+1]))
		}
	}
	if b.String() != "扁鹊诊断终端" {
		t.Fatalf("逐字节喂入结果错误：%q", b.String())
	}
}

func TestUTF8Stream非法字节吐替换符且不死循环(t *testing.T) {
	var s utf8Stream
	out := s.decode([]byte{0xff, 0xfe})
	if !strings.Contains(out, "�") {
		t.Fatalf("非法字节应吐替换符：%q", out)
	}
}

func TestUTF8Stream空输入(t *testing.T) {
	var s utf8Stream
	if got := s.decode(nil); got != "" {
		t.Fatalf("空输入应返回空串：%q", got)
	}
}

func Test票据一次性(t *testing.T) {
	m := New(Config{Enabled: true}, logx.NewStdLogger("terminal-test"))
	id, exp, err := m.IssueTicket("admin")
	if err != nil {
		t.Fatalf("签发失败：%v", err)
	}
	if exp.Before(time.Now()) {
		t.Fatal("票据过期时间应在未来")
	}
	user, err := m.ConsumeTicket(id)
	if err != nil {
		t.Fatalf("首次消费应成功：%v", err)
	}
	if user != "admin" {
		t.Fatalf("票据主体不符：期望 admin，实得 %q", user)
	}
	// ⭐ 一次性：用过即焚（票据落进 URL/日志，抓到也用不了）。
	if _, err := m.ConsumeTicket(id); err == nil {
		t.Fatal("票据二次消费应失败（用过即焚）")
	}
}

func Test票据过期后不可用(t *testing.T) {
	m := New(Config{Enabled: true, TicketTTL: time.Millisecond}, logx.NewStdLogger("terminal-test"))
	id, _, err := m.IssueTicket("admin")
	if err != nil {
		t.Fatalf("签发失败：%v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := m.ConsumeTicket(id); err == nil {
		t.Fatal("过期票据应不可用")
	}
}

func Test缺省硬关时不签发票据(t *testing.T) {
	m := New(Config{}, logx.NewStdLogger("terminal-test"))
	if m.Enabled() {
		t.Fatal("缺省应关闭")
	}
	if _, _, err := m.IssueTicket("admin"); err == nil {
		t.Fatal("缺省关闭时不应签发票据")
	}
}

func Test会话上限(t *testing.T) {
	m := New(Config{Enabled: true, MaxSessions: 1}, logx.NewStdLogger("terminal-test"))
	// 上限判定不依赖真起 PTY（起 shell 成本高且依赖平台）——直接测 Manager 的闸。
	m.mu.Lock()
	m.sessions["fake"] = &Session{}
	m.mu.Unlock()
	if _, err := m.Open("x", "admin", 80, 24, nil, nil); err == nil {
		t.Fatal("超过会话上限应拒绝")
	}
}

func Test空闲回收(t *testing.T) {
	m := New(Config{Enabled: true, IdleTimeout: time.Millisecond}, logx.NewStdLogger("terminal-test"))
	m.mu.Lock()
	m.sessions["stale"] = &Session{lastUsed: time.Now().Add(-time.Hour)}
	m.mu.Unlock()
	if n := m.ReapIdle(); n != 1 {
		t.Fatalf("应回收 1 条，实际 %d", n)
	}
	if m.Sessions() != 0 {
		t.Fatalf("回收后会话数应为 0，实际 %d", m.Sessions())
	}
}
