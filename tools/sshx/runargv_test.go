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

// --- RunArgv：单命令 argv 执行（security-assistant _run_remote 的执行内核） ---
// 进程内 sshd 桩复用 runsingle_test.go 的 startTestExecServer/dialTestExecServer。

func TestRunArgv(t *testing.T) {
	t.Run("argv 逐个 ShellQuote 空格连接后 exec（桩回显收到的命令串）", func(t *testing.T) {
		var got string
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			got = cmd
			_, _ = io.WriteString(ch, "out line\n")
			_, _ = io.WriteString(ch.Stderr(), "err line\n")
			sendExitStatus(ch, 0)
		})
		out, errOut, rc, err := conn.RunArgv("stub", []string{"echo", "hello world", "it's"}, 15)
		if err != nil {
			t.Fatal(err)
		}
		if want := `echo 'hello world' 'it'"'"'s'`; got != want {
			t.Fatalf("桩收到命令 = %q, want %q", got, want)
		}
		if out != "out line\n" || errOut != "err line\n" || rc != 0 {
			t.Fatalf("= (%q, %q, %d), want (out line\\n, err line\\n, 0)", out, errOut, rc)
		}
	})

	t.Run("rc!=0 不是错误：exit-status 7 → rc=7 且 err=nil", func(t *testing.T) {
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			sendExitStatus(ch, 7)
		})
		_, _, rc, err := conn.RunArgv("stub", []string{"false"}, 15)
		if err != nil {
			t.Fatalf("rc!=0 不应是错误: %v", err)
		}
		if rc != 7 {
			t.Fatalf("rc = %d, want 7", rc)
		}
	})

	t.Run("通道关闭无 exit-status → rc=-1 不算错误（paramiko recv_exit_status 语义）", func(t *testing.T) {
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			_, _ = io.WriteString(ch, "partial")
			// 不发 exit-status，直接 return → 桩关通道
		})
		out, _, rc, err := conn.RunArgv("stub", []string{"crash"}, 15)
		if err != nil {
			t.Fatalf("无 status 不算错误: %v", err)
		}
		if rc != -1 || out != "partial" {
			t.Fatalf("= (%q, %d), want (partial, -1)", out, rc)
		}
	})

	t.Run("超时 → ErrExecTimeout 且 rc=-1", func(t *testing.T) {
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			time.Sleep(3 * time.Second) // 不退出、无输出
		})
		start := time.Now()
		_, _, rc, err := conn.RunArgv("stub", []string{"sleep", "100"}, 1)
		if !errors.Is(err, ErrExecTimeout) {
			t.Fatalf("期望 ErrExecTimeout, got %v", err)
		}
		if rc != -1 {
			t.Fatalf("超时 rc = %d, want -1", rc)
		}
		if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
			t.Fatalf("超时预算失控: %v", elapsed)
		}
	})

	t.Run("非法 UTF-8 输出按 replace 解码（U+FFFD）", func(t *testing.T) {
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			_, _ = ch.Write([]byte{'o', 'k', 0xff})
			sendExitStatus(ch, 0)
		})
		out, _, _, err := conn.RunArgv("stub", []string{"binary"}, 15)
		if err != nil {
			t.Fatal(err)
		}
		if out != "ok\uFFFD" {
			t.Fatalf("= %q, want ok\\uFFFD", out)
		}
	})

	t.Run("空 argv → 空命令串（\" \".join([]) 语义）", func(t *testing.T) {
		var got string
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			got = cmd
			sendExitStatus(ch, 0)
		})
		if _, _, rc, err := conn.RunArgv("stub", nil, 15); err != nil || rc != 0 {
			t.Fatalf("= (%d, %v), want (0, nil)", rc, err)
		}
		if got != "" {
			t.Fatalf("桩收到命令 = %q, want 空串", got)
		}
	})
}

// TestRunArgvTimeoutWedge 同 TestBatchTimeoutWedge（finding M1 回归钉，
// 半开连接机理与冻结时机见 batch_test.go）：securityx 路径更糟——连接由
// 池持有，超时分支同步 <-done 挂死时连 Invalidate 都轮不到。断言 RunArgv
// 在预算内返回 ErrExecTimeout 且 rc=-1（错误语义不变）。
func TestRunArgvTimeoutWedge(t *testing.T) {
	execed := make(chan struct{})
	release := make(chan struct{})
	conn, freeze := dialViaFreezeProxy(t, func(cmd string, ch ssh.Channel) {
		close(execed) // exec 已抵达桩
		<-release     // 不发 exit-status 也不关通道
	})
	t.Cleanup(func() { close(release) })

	type result struct {
		rc  int
		err error
	}
	ch := make(chan result, 1)
	start := time.Now()
	go func() {
		_, _, rc, err := conn.RunArgv("stub", []string{"sleep", "100"}, 1)
		ch <- result{rc, err}
	}()
	<-execed
	freeze()
	select {
	case r := <-ch:
		if !errors.Is(r.err, ErrExecTimeout) {
			t.Fatalf("期望 ErrExecTimeout, got %v", r.err)
		}
		if r.rc != -1 {
			t.Fatalf("超时 rc = %d, want -1", r.rc)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunArgv 预算(1s)到期 2s 后仍未返回：超时分支同步 <-done 被半开连接挂死")
	}
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Fatalf("超时预算失控: %v", elapsed)
	}
}

// --- Conn.Alive：keepalive 探活 + 看门狗（池命中判活，防半开连接无界阻塞） ---

// withAliveWatchdog 注入探活看门狗窗口（默认 3s，测试缩到毫秒级）。
func withAliveWatchdog(t *testing.T, d time.Duration) {
	t.Helper()
	orig := aliveWatchdog
	aliveWatchdog = d
	t.Cleanup(func() { aliveWatchdog = orig })
}

// startSilentReqServer 进程内 sshd：公钥全收，但全局请求（keepalive 探活）
// **只排空不回包**——模拟半开连接（对端 TCP 存活但应用层失联）。
func startSilentReqServer(t *testing.T) string {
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
				go func() {
					for range reqs { // 不调 req.Reply：SendRequest(wantReply) 永挂
					}
				}()
				for newChan := range chans {
					ch, chReqs, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func(ch ssh.Channel, chReqs <-chan *ssh.Request) {
						defer func() { _ = ch.Close() }()
						for range chReqs {
						}
					}(ch, chReqs)
				}
			}(c)
		}
	}()
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().String()
}

// dialSilentReqServer 经真实 Dial 建连到"全局请求永不回包"桩（环境注入同
// dialTestExecServer）。
func dialSilentReqServer(t *testing.T) *Conn {
	t.Helper()
	dir := t.TempDir()
	addr := startSilentReqServer(t)
	port := strings.TrimPrefix(addr, "127.0.0.1:")
	writeConf(t, filepath.Join(dir, "a.conf"), "Host stub\n  HostName 127.0.0.1\n  Port "+port+"\n")
	withConfigDir(t, dir)
	withHome(t, t.TempDir())
	withKnownHosts(t, "")
	withStrictHostKey(t, false)
	withKeyFile(t, writeKeyPEM(t, dir, false, ""))
	withPasswordsDir(t, t.TempDir())
	conn, err := Dial("stub", 5)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestConnAlive(t *testing.T) {
	t.Run("健康连接：keepalive 有回包 → true", func(t *testing.T) {
		conn := dialTestExecServer(t, func(cmd string, ch ssh.Channel) {
			sendExitStatus(ch, 0)
		})
		if !conn.Alive() {
			t.Fatal("健康连接应判活（DiscardRequests 对 want-reply 回包）")
		}
	})

	t.Run("半开连接：请求永不回包 → 看门狗窗口内判死并关连接", func(t *testing.T) {
		withAliveWatchdog(t, 150*time.Millisecond)
		conn := dialSilentReqServer(t)
		start := time.Now()
		if conn.Alive() {
			t.Fatal("半开连接应判死")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Alive 必须在看门狗窗口内返回（不得无界阻塞）, 实际 %v", elapsed)
		}
		// 连接已随看门狗 Close：再次探活立即失败（解除阻塞的可观测证据）
		start = time.Now()
		if conn.Alive() {
			t.Fatal("已关闭连接应判死")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("已关闭连接的探活应立即失败, 实际 %v", elapsed)
		}
	})
}
