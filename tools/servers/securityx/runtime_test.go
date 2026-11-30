package securityx

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oekit/pkg/timex/clocktest"
	"golang.org/x/crypto/ssh"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ---- 可注入桩 ----

// withProbeFn 注入探测实现（隔离真实网络）。
func withProbeFn(t *testing.T, fn func(host string) error) {
	t.Helper()
	orig := probeFn
	probeFn = fn
	t.Cleanup(func() { probeFn = orig })
}

// withProbeClock 注入单调假时钟，返回推进函数。
func withProbeClock(t *testing.T) func(time.Duration) {
	t.Helper()
	orig := probeNow
	clk := clocktest.NewFakeClock(time.Unix(1_000_000, 0)) // 批732：换掉手搓 cur 闭包
	probeNow = clk.Now
	t.Cleanup(func() { probeNow = orig })
	return clk.Advance
}

// resetProbeState 清空探针缓存。
func resetProbeState(t *testing.T) {
	t.Helper()
	probeMu.Lock()
	probeCache = map[string]probeEntry{}
	probeMu.Unlock()
}

// withPool 换入独立连接池（隔离进程级单例），返回池。
func withPool(t *testing.T) *Pool {
	t.Helper()
	old := defaultPool
	p := NewPool()
	defaultPool = p
	t.Cleanup(func() {
		defaultPool = old
		p.Invalidate("")
	})
	return p
}

// --- 进程内 sshd 桩（与 internal/sshx 同款模式；跨包测试助手不可导入，此处落底） ---

func genSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTestKeyPEM(t *testing.T, dir string) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := pem.Encode(&buf, block); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "id_ed25519")
	writeFixture(t, path, buf.String())
	return path
}

// startStubServer 进程内 sshd：公钥全收；exec 请求交给 handler，返回后由桩发
// exit-status 并关通道。
func startStubServer(t *testing.T, handler func(cmd string, ch ssh.Channel)) string {
	t.Helper()
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return &ssh.Permissions{}, nil
		},
	}
	config.AddHostKey(genSigner(t))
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
					go serveStubChannel(ch, chReqs, handler)
				}
			}(c)
		}
	}()
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().String()
}

func serveStubChannel(ch ssh.Channel, chReqs <-chan *ssh.Request, handler func(string, ssh.Channel)) {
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

func sendStubExitStatus(ch ssh.Channel, rc int) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(rc)}))
}

// startSilentReqServer 进程内 sshd：公钥全收，但全局请求（keepalive 探活）
// **只排空不回包**——模拟半开连接（TCP 存活但对端应用层失联，SendRequest
// 永挂）。与 internal/sshx 同款桩跨包不可导入，此处落底。
func startSilentReqServer(t *testing.T) string {
	t.Helper()
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return &ssh.Permissions{}, nil
		},
	}
	config.AddHostKey(genSigner(t))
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
					for range reqs { // 不调 req.Reply：客户端 SendRequest(wantReply) 永挂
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

// withStubSSH 全套凭证平面注入（env 形态：sshx 包变量不可跨包注入）+ 桩 sshd +
// ssh_config 别名 stub → 127.0.0.1:port。返回后 CheckHostCached("stub") 的纯 TCP
// 探测与池 Dial 全链路均可真实走通且不触碰网络外主机。
func withStubSSH(t *testing.T, handler func(string, ssh.Channel)) {
	t.Helper()
	addr := startStubServer(t, handler)
	withStubSSHAddr(t, addr)
}

// withStubSSHAddr 同 withStubSSH 的凭证/别名注入，但指向调用方自备的 sshd
// 地址（半开连接等特殊桩场景）。
func withStubSSHAddr(t *testing.T, addr string) {
	t.Helper()
	dir := t.TempDir()
	port := strings.TrimPrefix(addr, "127.0.0.1:")
	writeFixture(t, filepath.Join(dir, "a.conf"),
		"Host stub\n  HostName 127.0.0.1\n  Port "+port+"\n")
	t.Setenv("BQ_SSH_CONFIG_DIR", dir)
	t.Setenv("BQ_SSH_PASSWORDS_DIR", t.TempDir())
	t.Setenv("AIOPS_SSH_KEY_PATH", writeTestKeyPEM(t, dir))
	t.Setenv("AIOPS_SSH_KNOWN_HOSTS", filepath.Join(t.TempDir(), "known_hosts")) // 缺失 → AutoAdd
	t.Setenv("AIOPS_SSH_STRICT_HOST_KEY", "false")
	t.Setenv("AIOPS_PROBE_TIMEOUT", "1")
}

// ---- BoundLines ----

func TestBoundLines(t *testing.T) {
	cases := []struct {
		name          string
		out           string
		max           int
		tail          bool
		wantOut       string
		wantTotal     int
		wantTruncated bool
	}{
		{"行数不超上限原样返回", "l1\nl2\nl3", 5, false, "l1\nl2\nl3", 3, false},
		{"恰好等于上限原样返回", "l1\nl2\nl3", 3, false, "l1\nl2\nl3", 3, false},
		{"超限保留头 max 行", "l1\nl2\nl3\nl4\nl5", 2, false, "l1\nl2", 5, true},
		{"超限 tail 保留尾 max 行", "l1\nl2\nl3\nl4\nl5", 2, true, "l4\nl5", 5, true},
		{"单行无换行", "only", 1, false, "only", 1, false},
		{"空 stdout（splitlines 为 0 行）", "", 3, false, "", 0, false},
		{"尾随换行不产生空末行", "a\nb\n", 1, false, "a", 2, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotOut, total, truncated := BoundLines(c.out, c.max, c.tail)
			if gotOut != c.wantOut || total != c.wantTotal || truncated != c.wantTruncated {
				t.Fatalf("BoundLines(%q, %d, %v) = (%q, %d, %v), want (%q, %d, %v)",
					c.out, c.max, c.tail, gotOut, total, truncated, c.wantOut, c.wantTotal, c.wantTruncated)
			}
		})
	}
}

// ---- CheckHostCached：探针缓存 TTL 10s ----

func TestCheckHostCached(t *testing.T) {
	newCountingProbe := func(err error) (func(string) error, *int) {
		n := 0
		return func(string) error { n++; return err }, &n
	}

	t.Run("TTL 内命中缓存只探测一次", func(t *testing.T) {
		resetProbeState(t)
		advance := withProbeClock(t)
		probe, n := newCountingProbe(nil)
		withProbeFn(t, probe)
		if err := CheckHostCached("203.0.113.9"); err != nil {
			t.Fatal(err)
		}
		if err := CheckHostCached("203.0.113.9"); err != nil {
			t.Fatal(err)
		}
		advance(9 * time.Second)
		if err := CheckHostCached("203.0.113.9"); err != nil {
			t.Fatal(err)
		}
		if *n != 1 {
			t.Fatalf("TTL 内应只探测一次, 实际 %d", *n)
		}
	})

	t.Run("恰好 TTL 时过期（now-at < TTL 严格小于）", func(t *testing.T) {
		resetProbeState(t)
		advance := withProbeClock(t)
		probe, n := newCountingProbe(nil)
		withProbeFn(t, probe)
		_ = CheckHostCached("203.0.113.9")
		advance(10 * time.Second)
		_ = CheckHostCached("203.0.113.9")
		if *n != 2 {
			t.Fatalf("恰满 10s 应重新探测, 实际 %d 次", *n)
		}
	})

	t.Run("失败结果同样缓存", func(t *testing.T) {
		resetProbeState(t)
		advance := withProbeClock(t)
		_ = advance
		wantErr := errors.New("host 203.0.113.9 不可达: SSH 端口 22 连接失败 (boom)")
		probe, n := newCountingProbe(wantErr)
		withProbeFn(t, probe)
		err1 := CheckHostCached("203.0.113.9")
		err2 := CheckHostCached("203.0.113.9")
		if *n != 1 {
			t.Fatalf("失败结果应缓存, 实际探测 %d 次", *n)
		}
		if err1 == nil || err1.Error() != wantErr.Error() || err2.Error() != wantErr.Error() {
			t.Fatalf("缓存错误串不一致: %v / %v", err1, err2)
		}
	})

	t.Run("本机 host 跳过探测且不进缓存", func(t *testing.T) {
		resetProbeState(t)
		withProbeClock(t)
		probe, n := newCountingProbe(nil)
		withProbeFn(t, probe)
		for _, h := range []string{"localhost", "127.0.0.1", "::1"} {
			if err := CheckHostCached(h); err != nil {
				t.Fatalf("本机 %s 应通过: %v", h, err)
			}
		}
		if *n != 0 {
			t.Fatalf("本机不应触发探测, 实际 %d 次", *n)
		}
	})

	t.Run("host 格式校验失败直接报错不探测", func(t *testing.T) {
		resetProbeState(t)
		withProbeClock(t)
		probe, n := newCountingProbe(nil)
		withProbeFn(t, probe)
		if err := CheckHostCached(""); err == nil || err.Error() != "host 为空" {
			t.Fatalf("空 host 错误串 = %v, want 'host 为空'", err)
		}
		if err := CheckHostCached("0.0.0.0"); err == nil ||
			err.Error() != "host 0.0.0.0 为保留/广播/链路本地地址" {
			t.Fatalf("保留地址错误串 = %v", err)
		}
		if *n != 0 {
			t.Fatalf("校验失败不应探测, 实际 %d 次", *n)
		}
	})
}

// ---- Pool ----

func TestPool(t *testing.T) {
	withStubSSH(t, func(cmd string, ch ssh.Channel) {
		_, _ = ch.Write([]byte("ok\n"))
		sendStubExitStatus(ch, 0)
	})

	dials := 0
	p := NewPool()
	p.dialFn = func(host string) (*sshx.Conn, error) {
		dials++
		return sshx.Dial(host, 5)
	}

	t.Run("Get 建连并缓存；命中健康直接复用（不重拨）", func(t *testing.T) {
		c1, err := p.Get("stub")
		if err != nil {
			t.Fatal(err)
		}
		c2, err := p.Get("stub")
		if err != nil {
			t.Fatal(err)
		}
		if c1 != c2 {
			t.Fatal("健康连接应复用同一实例")
		}
		if dials != 1 {
			t.Fatalf("复用不应重拨, dials=%d", dials)
		}
	})

	t.Run("命中失活连接 → 重建（is_active 否则重建语义）", func(t *testing.T) {
		c1, _ := p.Get("stub")
		_ = c1.Close() // 模拟传输层死亡 → keepalive 探测必失败
		c2, err := p.Get("stub")
		if err != nil {
			t.Fatal(err)
		}
		if c2 == c1 {
			t.Fatal("失活连接应重建")
		}
		if dials != 2 {
			t.Fatalf("应重拨一次, dials=%d", dials)
		}
	})

	t.Run("Invalidate(host) 丢弃单条，下次重建", func(t *testing.T) {
		if _, err := p.Get("stub"); err != nil {
			t.Fatal(err)
		}
		p.Invalidate("stub")
		if _, ok := p.clients["stub"]; ok {
			t.Fatal("Invalidate 后不应残留缓存条目")
		}
		if _, err := p.Get("stub"); err != nil {
			t.Fatal(err)
		}
		if dials != 3 {
			t.Fatalf("Invalidate 后应重拨, dials=%d", dials)
		}
	})

	t.Run("Invalidate(\"\") 等价 closeAll：清空全部", func(t *testing.T) {
		p.clients["other"] = p.clients["stub"] // 再塞一条别名条目
		p.Invalidate("")
		if len(p.clients) != 0 {
			t.Fatalf("closeAll 后池应清空, 残留 %d", len(p.clients))
		}
	})

	t.Run("Dial 失败报错且不入表", func(t *testing.T) {
		orig := p.dialFn
		p.dialFn = func(string) (*sshx.Conn, error) { return nil, errors.New("boom") }
		defer func() { p.dialFn = orig }()
		if _, err := p.Get("nope"); err == nil {
			t.Fatal("Dial 失败应报错")
		}
		if _, ok := p.clients["nope"]; ok {
			t.Fatal("失败连接不应入表")
		}
	})

	t.Run("半开连接：探活看门狗判死 → GetConn 重建（不得无界阻塞持锁）", func(t *testing.T) {
		// 全局请求永不回包的桩（模拟 NAT/conntrack 静默丢弃的半开空闲连接）：
		// 命中缓存的 Get 会走 Alive → SendRequest 无限挂起 → 看门狗（真实 3s）
		// Close 并判死 → 重建。断言 Get 在有界时间内返回且拿到新连接——
		// 若看门狗缺失，本测试将永久挂起（此前实现即此 bug 形态）。
		addr := startSilentReqServer(t)
		withStubSSHAddr(t, addr)
		p := withPool(t)
		c1, err := p.Get("stub")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		c2, err := p.Get("stub")
		if err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed > 8*time.Second {
			t.Fatalf("半开连接的 Get 必须在看门狗窗口内有界返回, 实际 %v", elapsed)
		}
		if c2 == c1 {
			t.Fatal("半开连接应被丢弃重建")
		}
		if got := p.clients["stub"]; got != c2 {
			t.Fatal("池应持有重建后的连接")
		}
		// 旧连接已被看门狗 Close：立即判死（连接已关，SendRequest 即刻报错）
		if c1.Alive() {
			t.Fatal("被看门狗关闭的旧连接应判死")
		}
	})
}

// ---- RunLocal ----

func TestRunLocal(t *testing.T) {
	t.Run("本地分支：rc/stdout/stderr strip", func(t *testing.T) {
		res := RunLocal("localhost", []string{"sh", "-c", "echo out; echo err 1>&2; exit 3"}, 10)
		if res.Command != "sh -c echo out; echo err 1>&2; exit 3" {
			t.Fatalf("command = %q", res.Command)
		}
		if res.ReturnCode == nil || *res.ReturnCode != 3 {
			t.Fatalf("returncode = %v, want 3", res.ReturnCode)
		}
		if res.Stdout != "out" || res.Stderr != "err" {
			t.Fatalf("= (%q, %q), want (out, err)", res.Stdout, res.Stderr)
		}
	})

	t.Run("text=True universal newlines：\\r\\n 归一", func(t *testing.T) {
		res := RunLocal("localhost", []string{"printf", "a\r\nb"}, 10)
		if res.Stdout != "a\nb" {
			t.Fatalf("stdout = %q, want a\\nb（universal newlines）", res.Stdout)
		}
	})

	t.Run("stdout strip 首尾空白", func(t *testing.T) {
		res := RunLocal("localhost", []string{"printf", "  padded  \n"}, 10)
		if res.Stdout != "padded" {
			t.Fatalf("stdout = %q, want padded", res.Stdout)
		}
	})

	t.Run("command not found → stderr 且 rc=nil", func(t *testing.T) {
		res := RunLocal("localhost", []string{"bq-definitely-missing-cmd-xyz"}, 10)
		if res.ReturnCode != nil {
			t.Fatalf("rc = %v, want nil", res.ReturnCode)
		}
		if !strings.HasPrefix(res.Stderr, "command not found: ") {
			t.Fatalf("stderr = %q, want 前缀 'command not found: '", res.Stderr)
		}
		if res.Stdout != "" {
			t.Fatalf("stdout = %q, want 空", res.Stdout)
		}
	})

	t.Run("超时 → 'command timed out after Ns' 且 rc=nil", func(t *testing.T) {
		start := time.Now()
		res := RunLocal("localhost", []string{"sleep", "5"}, 1)
		if res.ReturnCode != nil {
			t.Fatalf("rc = %v, want nil", res.ReturnCode)
		}
		if res.Stderr != "command timed out after 1s" {
			t.Fatalf("stderr = %q", res.Stderr)
		}
		if res.Stdout != "" || res.Stderr == "" {
			t.Fatalf("超时后 stdout 应为空: %q", res.Stdout)
		}
		if elapsed := time.Since(start); elapsed > 4*time.Second {
			t.Fatalf("超时预算失控: %v", elapsed)
		}
	})

	t.Run("空 argv → unexpected error 分支", func(t *testing.T) {
		res := RunLocal("localhost", nil, 10)
		if res.ReturnCode != nil || !strings.HasPrefix(res.Stderr, "unexpected error: ") {
			t.Fatalf("= (%v, %q), want (nil, 'unexpected error: ...')", res.ReturnCode, res.Stderr)
		}
	})

	t.Run("统一入口按 IsLocal 分派：远程 host 走 check_host（失败 → stderr）", func(t *testing.T) {
		resetProbeState(t)
		withProbeClock(t)
		withProbeFn(t, func(string) error { return errors.New("host 203.0.113.1 不可达: fake") })
		res := RunLocal("203.0.113.1", []string{"echo", "hi"}, 10)
		if res.ReturnCode != nil {
			t.Fatalf("rc = %v, want nil", res.ReturnCode)
		}
		if res.Stderr != "host 203.0.113.1 不可达: fake" {
			t.Fatalf("stderr = %q", res.Stderr)
		}
		if res.Stdout != "" || res.Command != "echo hi" {
			t.Fatalf("= (%q, %q)", res.Stdout, res.Command)
		}
	})
}

// ---- RunRemote ----

func TestRunRemote(t *testing.T) {
	t.Run("成功路径：argv 引用执行 + rc + strip（不归一换行）", func(t *testing.T) {
		resetProbeState(t)
		withStubSSH(t, func(cmd string, ch ssh.Channel) {
			// ShellQuote 语义：含控制字节/空格的 arg 单引号包裹（真实 \r\n 字节）
			if cmd != "printf '  a\r\nb  \n'" {
				t.Errorf("桩收到命令 = %q", cmd)
			}
			_, _ = ch.Write([]byte("  a\r\nb  \n"))
			sendStubExitStatus(ch, 0)
		})
		withPool(t)
		res := RunRemote("stub", []string{"printf", "  a\r\nb  \n"}, 15)
		if res.ReturnCode == nil || *res.ReturnCode != 0 {
			t.Fatalf("rc = %v, want 0", res.ReturnCode)
		}
		// 远程读侧 bytes.decode().strip()：strip 首尾、内嵌 \r\n 原样保留
		// （与本地 text=True universal newlines 的既知差异）。
		if res.Stdout != "a\r\nb" {
			t.Fatalf("stdout = %q, want \"a\\r\\nb\"", res.Stdout)
		}
		// payload["command"] 是原始 " ".join(command)，不经
		// shlex.quote。
		if want := "printf   a\r\nb  \n"; res.Command != want { // 分隔空格 + arg 自带两前导空格
			t.Fatalf("command = %q, want %q（原始 join，无引号）", res.Command, want)
		}
	})

	t.Run("远端 rc!=0 原样透传不是错误", func(t *testing.T) {
		resetProbeState(t)
		withStubSSH(t, func(cmd string, ch ssh.Channel) {
			_, _ = ch.Write([]byte("e\n"))
			_, _ = ch.Stderr().Write([]byte("bad\n"))
			sendStubExitStatus(ch, 3)
		})
		withPool(t)
		res := RunRemote("stub", []string{"false"}, 15)
		if res.ReturnCode == nil || *res.ReturnCode != 3 {
			t.Fatalf("rc = %v, want 3", res.ReturnCode)
		}
		if res.Stdout != "e" || res.Stderr != "bad" {
			t.Fatalf("= (%q, %q)", res.Stdout, res.Stderr)
		}
	})

	t.Run("check_host 校验失败 → stderr=错误串 rc=nil", func(t *testing.T) {
		res := RunRemote("0.0.0.0", []string{"echo"}, 5)
		if res.ReturnCode != nil {
			t.Fatalf("rc = %v, want nil", res.ReturnCode)
		}
		if res.Stderr != "host 0.0.0.0 为保留/广播/链路本地地址" {
			t.Fatalf("stderr = %q", res.Stderr)
		}
	})

	t.Run("探测失败 → stderr=原因 rc=nil", func(t *testing.T) {
		resetProbeState(t)
		withProbeClock(t)
		withProbeFn(t, func(string) error { return errors.New("host x 不可达: SSH 端口 22 连接失败 (refused)") })
		res := RunRemote("203.0.113.7", []string{"echo"}, 5)
		if res.ReturnCode != nil {
			t.Fatalf("rc = %v, want nil", res.ReturnCode)
		}
		if res.Stderr != "host x 不可达: SSH 端口 22 连接失败 (refused)" {
			t.Fatalf("stderr = %q", res.Stderr)
		}
	})

	t.Run("执行超时 → 'remote execution error: timed out' + invalidate 池连接", func(t *testing.T) {
		resetProbeState(t)
		withStubSSH(t, func(cmd string, ch ssh.Channel) {
			time.Sleep(3 * time.Second) // 不退出：超时路径
		})
		p := withPool(t)
		start := time.Now()
		res := RunRemote("stub", []string{"sleep", "100"}, 1)
		if res.ReturnCode != nil {
			t.Fatalf("rc = %v, want nil", res.ReturnCode)
		}
		if res.Stderr != "remote execution error: timed out" {
			t.Fatalf("stderr = %q", res.Stderr)
		}
		if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
			t.Fatalf("超时预算失控: %v", elapsed)
		}
		if len(p.clients) != 0 {
			t.Fatalf("远端异常后应 invalidate, 池残留 %d", len(p.clients))
		}
	})

	t.Run("超时保留已收部分 stdout（2026-10-02 安全批）", func(t *testing.T) {
		resetProbeState(t)
		withStubSSH(t, func(cmd string, ch ssh.Channel) {
			_, _ = ch.Write([]byte("partial line\n"))
			time.Sleep(3 * time.Second) // 不退出：超时路径
		})
		withPool(t)
		res := RunRemote("stub", []string{"sleep", "100"}, 1)
		if res.Stderr != "remote execution error: timed out" {
			t.Fatalf("stderr = %q", res.Stderr)
		}
		if res.Stdout != "partial line" {
			t.Fatalf("部分 stdout 应保留, got %q", res.Stdout)
		}
	})

	t.Run("Dial 失败 → 'remote execution error: ...' rc=nil 且不残留连接", func(t *testing.T) {
		resetProbeState(t)
		withProbeClock(t)
		// 203.0.113.7 是 TEST-NET 文档地址：ValidateHost 放行、IsLocal 否；
		// 探测注入成功以抵达 Dial 分支，Dial 走真实连接（沙箱必然失败）。
		withProbeFn(t, func(string) error { return nil })
		p := withPool(t)
		p.dialFn = func(string) (*sshx.Conn, error) { return nil, errors.New("auth failed") }
		res := RunRemote("203.0.113.7", []string{"echo"}, 5)
		if res.ReturnCode != nil {
			t.Fatalf("rc = %v, want nil", res.ReturnCode)
		}
		if res.Stderr != "remote execution error: auth failed" {
			t.Fatalf("stderr = %q", res.Stderr)
		}
		if len(p.clients) != 0 {
			t.Fatalf("池不应残留: %d", len(p.clients))
		}
	})
}

// ---- RunResult JSON 形态（returncode: null 语义） ----

func TestRunResultJSON(t *testing.T) {
	t.Run("rc=nil 序列化为 null", func(t *testing.T) {
		got := resultMarshal(RunResult{Command: "echo hi"})
		want := `{"command":"echo hi","returncode":null,"stdout":"","stderr":""}`
		if got != want {
			t.Fatalf("= %s, want %s", got, want)
		}
	})
	t.Run("rc 有值原样输出", func(t *testing.T) {
		rc := 3
		got := resultMarshal(RunResult{Command: "x", ReturnCode: &rc, Stdout: "o", Stderr: "e"})
		want := `{"command":"x","returncode":3,"stdout":"o","stderr":"e"}`
		if got != want {
			t.Fatalf("= %s, want %s", got, want)
		}
	})
}
