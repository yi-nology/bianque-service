package terminalx

import (
	"errors"
	"regexp"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// fakeConn 会话测试桩：nil client 的零值 Conn（Close 有 nil 守卫，安全）。
func fakeConn() *sshx.Conn { return &sshx.Conn{} }

// newTestSessions 注入桩 dial/exec 与可控时钟的会话池。
func newTestSessions(t *testing.T, start time.Time) (*Sessions, func(time.Duration)) {
	t.Helper()
	s := NewSessions()
	now := start
	s.nowFn = func() time.Time { return now }
	s.dialFn = func(host string, timeout int) (*sshx.Conn, error) { return fakeConn(), nil }
	advance := func(d time.Duration) { now = now.Add(d) }
	return s, advance
}

var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{12}$`)

// --- Create ---

// 移植真相源：terminal-assistant/ssh_pool.py:320-329（create_session：先 _connect
// 成功才建 Session 入表；session_id = uuid.uuid4().hex[:12]）。
func TestSessionsCreate(t *testing.T) {
	t.Run("uuid4 hex[:12] 形态 + Dial 超时参数透传", func(t *testing.T) {
		t.Setenv("AIOPS_SSH_TIMEOUT", "")
		t.Setenv("SSH_TIMEOUT", "")
		s, _ := newTestSessions(t, time.Unix(1700000000, 0))
		var gotHost string
		var gotTimeout int
		s.dialFn = func(host string, timeout int) (*sshx.Conn, error) {
			gotHost, gotTimeout = host, timeout
			return fakeConn(), nil
		}
		sid, err := s.Create("web1")
		if err != nil {
			t.Fatal(err)
		}
		if !sessionIDRe.MatchString(sid) {
			t.Fatalf("session_id = %q, want 12 位小写 hex（uuid4.hex[:12]）", sid)
		}
		if gotHost != "web1" || gotTimeout != 30 {
			t.Fatalf("dial 参数 = (%q, %d), want (web1, 30)", gotHost, gotTimeout)
		}
	})

	t.Run("Dial 失败 → 报错且不入表", func(t *testing.T) {
		s, _ := newTestSessions(t, time.Unix(1700000000, 0))
		s.dialFn = func(string, int) (*sshx.Conn, error) {
			return nil, errors.New("SSH connect to web1 超时/失败（>30s）: refused")
		}
		if _, err := s.Create("web1"); err == nil {
			t.Fatal("期望 Dial 失败报错")
		}
		if len(s.List()) != 0 {
			t.Fatal("Dial 失败不应入表")
		}
	})

	t.Run("id 唯一（1000 次无碰撞，Python 同概率域）", func(t *testing.T) {
		s, _ := newTestSessions(t, time.Unix(1700000000, 0))
		s.dialFn = func(string, int) (*sshx.Conn, error) { return fakeConn(), nil }
		seen := map[string]bool{}
		for range 1000 {
			sid, err := s.Create("h")
			if err != nil {
				t.Fatal(err)
			}
			if seen[sid] {
				t.Fatalf("session_id 碰撞: %s", sid)
			}
			seen[sid] = true
		}
	})
}

// --- List ---

// 移植真相源：terminal-assistant/ssh_pool.py:352-363（list_sessions 字段集：
// session_id/host/cwd/created_at/last_active，cwd 恒 "/"，迭代序=插入序）。
func TestSessionsList(t *testing.T) {
	base := time.Unix(1700000000, 500000000)
	s, advance := newTestSessions(t, base)
	sid1, _ := s.Create("web1")
	advance(10 * time.Second)
	sid2, _ := s.Create("web2")

	views := s.List()
	if len(views) != 2 {
		t.Fatalf("len = %d, want 2", len(views))
	}
	if views[0].SessionID != sid1 || views[1].SessionID != sid2 {
		t.Fatalf("迭代序应保持插入序: %v", views)
	}
	v := views[0]
	if v.Host != "web1" || v.Cwd != "/" {
		t.Fatalf("= %+v, want host=web1 cwd=/", v)
	}
	if v.CreatedAt != 1700000000.5 || v.LastActive != 1700000000.5 {
		t.Fatalf("时间字段 = (%v, %v), want epoch 秒浮点", v.CreatedAt, v.LastActive)
	}
	if views[1].CreatedAt != 1700000010.5 {
		t.Fatalf("第二个会话 created_at = %v, want 1700000010.5", views[1].CreatedAt)
	}

	t.Run("ExecuteIn 刷新 last_active（不回写 created_at）", func(t *testing.T) {
		s.execFn = func(*sshx.Conn, string, string, int) (ExecResult, error) { return ExecResult{}, nil }
		if _, err := s.ExecuteIn(sid2, "cmd", 5); err != nil {
			t.Fatal(err)
		}
		views := s.List()
		if views[1].LastActive != 1700000010.5 {
			t.Fatalf("last_active 应刷新为执行时刻: %v", views[1].LastActive)
		}
		if views[1].CreatedAt != 1700000010.5 {
			t.Fatalf("created_at 不应被改写: %v", views[1].CreatedAt)
		}
	})

	t.Run("空池 → 空切片（Python []）", func(t *testing.T) {
		empty, _ := newTestSessions(t, time.Unix(0, 0))
		if views := empty.List(); len(views) != 0 {
			t.Fatalf("= %v, want 空", views)
		}
	})
}

// --- Close ---

// 移植真相源：terminal-assistant/ssh_pool.py:344-350（close_session：pop 语义，
// 两次关同一 id → False）。
func TestSessionsClose(t *testing.T) {
	s, _ := newTestSessions(t, time.Unix(1700000000, 0))
	sid, _ := s.Create("web1")
	if !s.Close(sid) {
		t.Fatal("首次 Close 应为 true")
	}
	if s.Close(sid) {
		t.Fatal("二次 Close 应为 false")
	}
	if views := s.List(); len(views) != 0 {
		t.Fatal("Close 后应出表")
	}
	if s.Close("ghost0000001") {
		t.Fatal("未知 id 应为 false")
	}
}

// --- ExecuteIn：TTL 惰性过期 ---

// 移植真相源：terminal-assistant/ssh_pool.py:331-342（execute_in_session：缺失或
// now - last_active > ttl → KeyError("SESSION_EXPIRED: ...")；恰好等于 ttl 仍有效；
// 取出即刷新 last_active 再执行）。
func TestSessionsExecuteInTTL(t *testing.T) {
	execCalls := 0
	newPool := func(t *testing.T) (*Sessions, func(time.Duration), string) {
		s, advance := newTestSessions(t, time.Unix(1700000000, 0))
		s.dialFn = func(string, int) (*sshx.Conn, error) { return fakeConn(), nil }
		s.execFn = func(*sshx.Conn, string, string, int) (ExecResult, error) {
			execCalls++
			return ExecResult{Stdout: "ok"}, nil
		}
		sid, err := s.Create("web1")
		if err != nil {
			t.Fatal(err)
		}
		return s, advance, sid
	}

	t.Run("TTL 内可执行", func(t *testing.T) {
		t.Setenv("SESSION_TTL", "1800")
		s, advance, sid := newPool(t)
		advance(1799 * time.Second)
		res, err := s.ExecuteIn(sid, "cmd", 5)
		if err != nil || res.Stdout != "ok" {
			t.Fatalf("= (%+v, %v), want ok", res, err)
		}
	})

	t.Run("恰好等于 TTL 仍有效（严格大于才过期）", func(t *testing.T) {
		t.Setenv("SESSION_TTL", "1800")
		s, advance, sid := newPool(t)
		advance(1800 * time.Second)
		if _, err := s.ExecuteIn(sid, "cmd", 5); err != nil {
			t.Fatalf("恰好 TTL 不应过期: %v", err)
		}
	})

	t.Run("超时惰性过期：错误消息与出表、连接关闭", func(t *testing.T) {
		t.Setenv("SESSION_TTL", "1800")
		s, advance, sid := newPool(t)
		advance(1801 * time.Second)
		_, err := s.ExecuteIn(sid, "cmd", 5)
		if !errors.Is(err, ErrSessionExpired) {
			t.Fatalf("期望 ErrSessionExpired, got %v", err)
		}
		want := "SESSION_EXPIRED: 会话 " + sid + " 已超时（TTL=1800s）"
		if err.Error() != want {
			t.Fatalf("= %q, want %q", err.Error(), want)
		}
		if s.Close(sid) {
			t.Fatal("过期会话应已出表")
		}
	})

	t.Run("缺失 id → SESSION_EXPIRED", func(t *testing.T) {
		t.Setenv("SESSION_TTL", "1800")
		s, _, _ := newPool(t)
		_, err := s.ExecuteIn("ghost0000001", "cmd", 5)
		if !errors.Is(err, ErrSessionExpired) {
			t.Fatalf("期望 ErrSessionExpired, got %v", err)
		}
		want := "SESSION_EXPIRED: 会话 ghost0000001 不存在或已过期"
		if err.Error() != want {
			t.Fatalf("= %q, want %q", err.Error(), want)
		}
	})

	t.Run("TTL 读 env SESSION_TTL", func(t *testing.T) {
		t.Setenv("SESSION_TTL", "10")
		s, advance, sid := newPool(t)
		advance(11 * time.Second)
		if _, err := s.ExecuteIn(sid, "cmd", 5); !errors.Is(err, ErrSessionExpired) {
			t.Fatalf("SESSION_TTL=10 时 11s 应过期: %v", err)
		}
	})

	t.Run("执行出错不影响会话存续（Python 先刷新再执行）", func(t *testing.T) {
		t.Setenv("SESSION_TTL", "1800")
		s, advance, sid := newPool(t)
		s.execFn = func(*sshx.Conn, string, string, int) (ExecResult, error) {
			return ExecResult{}, errors.New("timed out")
		}
		advance(100 * time.Second)
		if _, err := s.ExecuteIn(sid, "cmd", 5); err == nil {
			t.Fatal("期望执行错误")
		}
		// last_active 已刷新到 T0+100：再过 1799s 内仍有效
		advance(100 * time.Second)
		s.execFn = func(*sshx.Conn, string, string, int) (ExecResult, error) {
			return ExecResult{Stdout: "ok"}, nil
		}
		if _, err := s.ExecuteIn(sid, "cmd", 5); err != nil {
			t.Fatalf("刷新语义应使会话续命: %v", err)
		}
	})
}
