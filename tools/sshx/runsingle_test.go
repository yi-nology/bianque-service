package sshx

import (
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// --- sudo 密码提示正则（表驱动） ---

// 移植真相源：terminal-assistant/ssh_pool.py:24-29：
// re.compile(r"\[sudo\]\s+password\s+for\s+\w+|sudo.+密码：|请输入密码", re.IGNORECASE)
// re.search 非锚定查找 → Go regexp 默认同义。
func TestHasSudoPasswordPrompt(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"[sudo] password for zhang: ", true},
		{"[sudo] password for root:", true},
		{"some prefix [sudo] password for user1", true}, // re.search 非锚定
		{"[SUDO] PASSWORD FOR ROOT", true},              // IGNORECASE
		{"sudo: 密码： ", true},                            // sudo.+密码：
		{"请输入密码", true},
		{"请输入密码：", true},
		{"Password: ", false},      // 无 sudo 前缀的普通提示不命中（防误报）
		{"[sudo] password", false}, // 缺 for \w+ 部分
		{"", false},
		{"normal output", false},
	}
	for _, c := range cases {
		if got := HasSudoPasswordPrompt(c.text); got != c.want {
			t.Fatalf("HasSudoPasswordPrompt(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

// --- 进程内 sshd 桩（session 通道 + exec 请求），供 RunSingle 走真实 channel ---

// startTestExecServer 进程内 sshd：公钥全收；把 exec 请求的命令交给 handler，
// handler 返回后由桩发送 exit-status 并关通道。返回监听地址。
func startTestExecServer(t *testing.T, handler func(cmd string, ch ssh.Channel)) string {
	t.Helper()
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return &ssh.Permissions{}, nil
		},
	}
	config.AddHostKey(genHostSigner(t))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sconn, chans, reqs, err := ssh.NewServerConn(c, config)
				if err != nil {
					_ = c.Close()
					return
				}
				defer func() { _ = sconn.Close() }()
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					ch, chReqs, err := newChan.Accept()
					if err != nil {
						continue
					}
					go serveExecChannel(ch, chReqs, handler)
				}
			}(c)
		}
	}()
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().String()
}

// serveExecChannel 处理单条 session 通道：读 exec 请求 → 交 handler →
// 桩发送 exit-status → 关通道。sendStatus=false 的桩（sudo/超时场景）不发
// exit-status，由 handler 自行决定是否补发。
func serveExecChannel(ch ssh.Channel, chReqs <-chan *ssh.Request, handler func(string, ssh.Channel)) {
	defer func() { _ = ch.Close() }()
	for req := range chReqs {
		if req.Type != "exec" {
			_ = req.Reply(false, nil)
			continue
		}
		var payload struct{ Command string }
		if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
			_ = req.Reply(false, nil)
			return
		}
		_ = req.Reply(true, nil)
		handler(payload.Command, ch)
		return
	}
}

// sendExitStatus 桩发送 exit-status 请求（rc 语义与 sshd 一致）。
func sendExitStatus(ch ssh.Channel, rc int) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(rc)}))
}

// dialTestExecServer 起桩 sshd 并经真实 Dial 建连（known_hosts/AutoAdd 等全链路
// 走测试注入环境，不触碰真实凭证）。
func dialTestExecServer(t *testing.T, handler func(string, ssh.Channel)) *Conn {
	t.Helper()
	dir := t.TempDir()
	addr := startTestExecServer(t, handler)
	port := strings.TrimPrefix(addr, "127.0.0.1:")
	writeConf(t, filepath.Join(dir, "a.conf"), "Host stub\n  HostName 127.0.0.1\n  Port "+port+"\n")
	withConfigDir(t, dir)
	withHome(t, t.TempDir()) // known_hosts 缺失 → AutoAdd 放行
	withKnownHosts(t, "")
	withStrictHostKey(t, false)
	withKeyFile(t, writeKeyPEM(t, dir, false, "")) // 桩 sshd 公钥全收，任一密钥可过
	withPasswordsDir(t, t.TempDir())
	conn, err := Dial("stub", 5)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// withSniffWait 注入 sudo 嗅探窗口（默认 5s，测试缩到毫秒级）。
func withSniffWait(t *testing.T, d time.Duration) {
	t.Helper()
	orig := sudoSniffWait
	sudoSniffWait = d
	t.Cleanup(func() { sudoSniffWait = orig })
}

// --- RunSingle ---

func TestRunSingle(t *testing.T) {
	t.Run("正常执行：stdout/stderr/rc 全收（rc=0）", func(t *testing.T) {
		withSniffWait(t, 200*time.Millisecond)
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			_, _ = io.WriteString(ch, "hi\n")
			_, _ = io.WriteString(ch.Stderr(), "warn line\n")
			sendExitStatus(ch, 0)
		})
		out, errOut, rc, err := conn.RunSingle("stub", "echo hi", 15, true)
		if err != nil {
			t.Fatal(err)
		}
		if out != "hi\n" || errOut != "warn line\n" || rc != 0 {
			t.Fatalf("= (%q, %q, %d), want (hi\\n, warn line\\n, 0)", out, errOut, rc)
		}
	})

	t.Run("rc!=0 不是错误：exit-status 3 → rc=3 且 err=nil", func(t *testing.T) {
		withSniffWait(t, 200*time.Millisecond)
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			sendExitStatus(ch, 3)
		})
		_, _, rc, err := conn.RunSingle("stub", "exit 3", 15, true)
		if err != nil {
			t.Fatalf("rc!=0 不应是错误: %v", err)
		}
		if rc != 3 {
			t.Fatalf("rc = %d, want 3", rc)
		}
	})

	t.Run("5s 窗口内 stderr 命中 sudo 提示 → ErrSudoPassword（即便尚未退出）", func(t *testing.T) {
		withSniffWait(t, 150*time.Millisecond)
		release := make(chan struct{})
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			_, _ = io.WriteString(ch.Stderr(), "[sudo] password for zhang: ")
			<-release // 不发 exit-status，模拟 sudo 等密码挂起
		})
		t.Cleanup(func() { close(release) })
		start := time.Now()
		_, _, rc, err := conn.RunSingle("stub", "sudo id", 15, true)
		if !errors.Is(err, ErrSudoPassword) {
			t.Fatalf("期望 ErrSudoPassword, got %v", err)
		}
		if rc != -1 {
			t.Fatalf("无 exit status 时 rc = %d, want -1", rc)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("应在嗅探窗口内返回，实际 %v", elapsed)
		}
	})

	t.Run("嗅探未命中 → 按 timeout 继续等待，超时报 ErrExecTimeout", func(t *testing.T) {
		withSniffWait(t, 100*time.Millisecond)
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			time.Sleep(3 * time.Second) // 不退出、无输出
		})
		start := time.Now()
		_, _, rc, err := conn.RunSingle("stub", "sleep 100", 1, true)
		if !errors.Is(err, ErrExecTimeout) {
			t.Fatalf("期望 ErrExecTimeout, got %v", err)
		}
		if rc != -1 {
			t.Fatalf("超时 rc = %d, want -1", rc)
		}
		// 嗅探窗口(100ms) + timeout(1s) 预算，超出说明等待语义坏了
		if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
			t.Fatalf("超时预算失控: %v", elapsed)
		}
	})

	t.Run("嗅探未命中但命令随后完成 → 正常返回（等待续命语义）", func(t *testing.T) {
		withSniffWait(t, 100*time.Millisecond)
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			time.Sleep(400 * time.Millisecond) // 越过嗅探窗口后在 timeout 预算内完成
			_, _ = io.WriteString(ch, "late\n")
			sendExitStatus(ch, 0)
		})
		out, _, rc, err := conn.RunSingle("stub", "slow cmd", 5, true)
		if err != nil || rc != 0 || out != "late\n" {
			t.Fatalf("= (%q, %d, %v), want (late\\n, 0, nil)", out, rc, err)
		}
	})

	t.Run("通道关闭无 exit-status → rc=-1 不算错误（Python exit_status None 语义）", func(t *testing.T) {
		withSniffWait(t, 200*time.Millisecond)
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			_, _ = io.WriteString(ch, "partial")
			// 直接 return → serveExecChannel 关通道，无 exit-status
		})
		out, _, rc, err := conn.RunSingle("stub", "crash", 15, true)
		if err != nil {
			t.Fatalf("无 status 不算错误: %v", err)
		}
		if rc != -1 || out != "partial" {
			t.Fatalf("= (%q, %d), want (partial, -1)", out, rc)
		}
	})

	t.Run("非法 UTF-8 输出按 replace 解码（U+FFFD）", func(t *testing.T) {
		withSniffWait(t, 200*time.Millisecond)
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			_, _ = ch.Write([]byte{'o', 'k', 0xff})
			sendExitStatus(ch, 0)
		})
		out, _, _, err := conn.RunSingle("stub", "binary", 15, true)
		if err != nil {
			t.Fatal(err)
		}
		if out != "ok\uFFFD" {
			t.Fatalf("= %q, want ok\\uFFFD", out)
		}
	})

	t.Run("sudoSniff=false → 不嗅探直接等 timeout", func(t *testing.T) {
		withSniffWait(t, time.Hour) // 若误嗅探，测试将挂到嗅探窗口而非 1s 预算
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			_, _ = io.WriteString(ch.Stderr(), "[sudo] password for zhang: ")
			time.Sleep(3 * time.Second)
		})
		start := time.Now()
		_, _, _, err := conn.RunSingle("stub", "sudo id", 1, false)
		if !errors.Is(err, ErrExecTimeout) {
			t.Fatalf("sudoSniff=false 应按纯超时处理, got %v", err)
		}
		if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
			t.Fatalf("应按 timeout=1s 超时, 实际 %v", elapsed)
		}
	})
}
