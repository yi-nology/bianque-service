package sshx

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// delimiter = "__AIOPS_BATCH_DELIM__"；combined = "\n".join(f"{c}\necho {delimiter}" for c in commands)。
func TestBuildBatchScript(t *testing.T) {
	t.Run("空命令列表→空脚本", func(t *testing.T) {
		if got := buildBatchScript(nil, "D"); got != "" {
			t.Fatalf("buildBatchScript(nil) = %q, want \"\"", got)
		}
	})
	t.Run("单条命令", func(t *testing.T) {
		want := "uname -a\necho D"
		if got := buildBatchScript([]string{"uname -a"}, "D"); got != want {
			t.Fatalf("= %q, want %q", got, want)
		}
	})
	t.Run("多条命令以\\n join", func(t *testing.T) {
		want := "c1\necho D\nc2\necho D\nc3\necho D"
		if got := buildBatchScript([]string{"c1", "c2", "c3"}, "D"); got != want {
			t.Fatalf("= %q, want %q", got, want)
		}
	})
	t.Run("ask-ops 固定定界符常量", func(t *testing.T) {
		if BatchDelim != "__AIOPS_BATCH_DELIM__" {
			t.Fatalf("BatchDelim = %q, want __AIOPS_BATCH_DELIM__", BatchDelim)
		}
	})
}

// parts = raw.split(delimiter)；len(parts) > len(commands)+1 → 碰撞 SSHError（未包
// "SSH batch to ... failed" 外壳）；len(parts) < len(commands) → 补 ""；
// 返回 [p.lstrip("\n") for p in parts[:len(commands)]]。
func TestSplitBatchOut(t *testing.T) {
	t.Run("正常两段：首段保内容、后续段 lstrip 换行、丢弃尾部剩余", func(t *testing.T) {
		// 远端串行输出 "O1\nD\nO2\nD\n" → split → ["O1\n", "\nO2\n", "\n"]
		got, err := splitBatchOut("O1\nD\nO2\nD\n", "D", "h", 2)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"O1\n", "O2\n"}
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("= %q, want %q", got, want)
		}
	})
	t.Run("段数不足补空串", func(t *testing.T) {
		got, err := splitBatchOut("O1\nD", "D", "h", 3)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"O1\n", "", ""}
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("= %q, want %q", got, want)
		}
	})
	t.Run("空输出补全为空串", func(t *testing.T) {
		got, err := splitBatchOut("", "D", "h", 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0] != "" || got[1] != "" {
			t.Fatalf("= %q, want [\"\" \"\"]", got)
		}
	})
	t.Run("lstrip 只剥换行、保留空白与后续内容", func(t *testing.T) {
		got, err := splitBatchOut("\n\n  x\nD\n", "D", "h", 1)
		if err != nil {
			t.Fatal(err)
		}
		if got[0] != "  x\n" {
			t.Fatalf("= %q, want \"  x\\n\"", got[0])
		}
	})
	t.Run("段数恰为 n+1 不算碰撞", func(t *testing.T) {
		if _, err := splitBatchOut("a\nD\nb\nD\n", "D", "h", 2); err != nil {
			t.Fatalf("n+1 段不应报碰撞: %v", err)
		}
	})
	t.Run("碰撞：段数 > n+1 → 错误串逐字节一致", func(t *testing.T) {
		_, err := splitBatchOut("a\nD\nbad D out\nb\nD\n", "D", "myhost", 2)
		if err == nil {
			t.Fatal("期望碰撞错误")
		}
		want := "SSH batch delimiter collision: a command's output contained the delimiter 'D', results unreliable (host=myhost)"
		if err.Error() != want {
			t.Fatalf("= %q\nwant %q", err.Error(), want)
		}
	})
}

// --- 超时路径收口（finding M1 回归钉）：半开连接下通道级 Close 不解阻塞本地 Wait ---
//
// x/crypto v0.56.0 取证：(*channel).Close（channel.go:629-636）仅发送
// CHANNEL_CLOSE 包，不关本地读管道与 ch.msg；本地解阻塞只发生在对端关闭
// （handlePacket 收到 msgChannelClose 时回显并 close）或连接级 dropAll。
// 进程内桩的对端 mux 会自动回显，故既有超时测试测不出该差异——须用冻结
// 代理模拟 NAT/conntrack 静默丢弃的半开连接：CHANNEL_CLOSE 发不出去、
// 回显回不来，超时分支同步 <-done 即挂死击穿预算。

// startFreezeProxy 在客户端与桩 sshd 之间架一条可"冻结"的 TCP 转发代理。
// freeze 后双向只读弃不转发：TCP 不断开（无 FIN/RST）但报文永不到达对端。
func startFreezeProxy(t *testing.T, target string) (addr string, freeze func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	var mu sync.Mutex
	frozen := false
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", target)
			if err != nil {
				_ = c.Close()
				return
			}
			pump := func(dst, src net.Conn) {
				buf := make([]byte, 16*1024)
				for {
					n, rerr := src.Read(buf)
					mu.Lock()
					drop := frozen
					mu.Unlock()
					if n > 0 && !drop {
						if _, werr := dst.Write(buf[:n]); werr != nil {
							return
						}
					}
					if rerr != nil {
						return
					}
				}
			}
			go pump(s, c)
			go pump(c, s)
		}
	}()
	return l.Addr().String(), func() {
		mu.Lock()
		frozen = true
		mu.Unlock()
	}
}

// dialViaFreezeProxy 起桩 sshd + 冻结代理并经真实 Dial 建连（环境注入同
// dialTestExecServer，不触碰真实凭证）；返回连接与 freeze 函数。
func dialViaFreezeProxy(t *testing.T, handler func(string, ssh.Channel)) (*Conn, func()) {
	t.Helper()
	dir := t.TempDir()
	stubAddr := startTestExecServer(t, handler)
	proxyAddr, freeze := startFreezeProxy(t, stubAddr)
	port := strings.TrimPrefix(proxyAddr, "127.0.0.1:")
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
	return conn, freeze
}

// TestBatchTimeoutWedge 预算超时路径必须在预算内返回：半开连接下通道级
// session.Close() 不解除本地 Run 阻塞，超时分支同步 <-done 会挂死（batch
// 路径的调用方 execBatch 的 defer conn.Close 到不了这里）。断言返回与错误
// 串语义不变。
// 冻结时机：exec 已抵达桩（NewSession/Start 均已过线）之后——预算到期时
// 发出的 CHANNEL_CLOSE 收口报文对端永远收不到、回显也回不来。
func TestBatchTimeoutWedge(t *testing.T) {
	execed := make(chan struct{})
	release := make(chan struct{})
	conn, freeze := dialViaFreezeProxy(t, func(cmd string, ch ssh.Channel) {
		close(execed) // exec 已抵达桩
		<-release     // 不发 exit-status 也不关通道
	})
	t.Cleanup(func() { close(release) })

	type result struct {
		out []string
		err error
	}
	ch := make(chan result, 1)
	start := time.Now()
	go func() {
		out, err := conn.Batch("stub", []string{"sleep 100"}, 1, BatchDelim)
		ch <- result{out, err}
	}()
	<-execed
	freeze()
	select {
	case r := <-ch:
		// 2026-10-02 深度优化轮：超时不再丢已收输出——错误串追加
		// " (partial output returned)" 且可 errors.Is ErrBatchTimeout。
		want := "SSH batch to stub failed: timed out (partial output returned)"
		if r.err == nil || r.err.Error() != want {
			t.Fatalf("超时错误语义变化: %v, want %q", r.err, want)
		}
		if !errors.Is(r.err, ErrBatchTimeout) {
			t.Fatalf("应可 errors.Is ErrBatchTimeout: %v", r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Batch 预算(1s)到期 2s 后仍未返回：超时分支同步 <-done 被半开连接挂死")
	}
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Fatalf("超时预算失控: %v", elapsed)
	}
}
