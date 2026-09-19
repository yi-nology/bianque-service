package sshx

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

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// --- 可注入环境 ---

func withKeyFile(t *testing.T, path string) {
	t.Helper()
	orig := keyFileFn
	keyFileFn = func() string { return path }
	t.Cleanup(func() { keyFileFn = orig })
}

func withPassphrase(t *testing.T, pass string) {
	t.Helper()
	orig := passphraseFn
	passphraseFn = func() string { return pass }
	t.Cleanup(func() { passphraseFn = orig })
}

func withKnownHosts(t *testing.T, path string) {
	t.Helper()
	orig := knownHostsFn
	knownHostsFn = func() string { return path }
	t.Cleanup(func() { knownHostsFn = orig })
}

func withStrictHostKey(t *testing.T, strict bool) {
	t.Helper()
	orig := strictHostKeyFn
	strictHostKeyFn = func() bool { return strict }
	t.Cleanup(func() { strictHostKeyFn = orig })
}

// genHostSigner 生成测试用 ed25519 主机密钥 signer。
func genHostSigner(t *testing.T) ssh.Signer {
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

// genHostKey 生成测试用 ed25519 主机密钥。
func genHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	return genHostSigner(t).PublicKey()
}

// writeKeyPEM 生成 ed25519 私钥 PEM 文件（可选加密），返回路径。
func writeKeyPEM(t *testing.T, dir string, encrypted bool, pass string) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if encrypted {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(pass))
	} else {
		block, err = ssh.MarshalPrivateKey(priv, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := pem.Encode(&buf, block); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "id_ed25519")
	writeConf(t, path, buf.String())
	return path
}

// --- 纯逻辑：hardTimeout / jumpAliasOf / newForwardAddr / resolveAuth ---

// 移植真相源：ask-ops/common.py:343（_t.join(min(timeout + 5, 30))，防冻结）。
func TestHardTimeout(t *testing.T) {
	cases := []struct {
		in   int
		want time.Duration
	}{
		{0, 5 * time.Second},
		{1, 6 * time.Second},
		{15, 20 * time.Second},
		{25, 30 * time.Second},
		{100, 30 * time.Second},
	}
	for _, c := range cases {
		if got := hardTimeout(c.in); got != c.want {
			t.Fatalf("hardTimeout(%d) = %v, want %v", c.in, got, c.want)
		}
	}
}

// 移植真相源：ask-ops/common.py:313（proxyjump.split()[0].rsplit("@", 1)[-1]）。
func TestJumpAliasOf(t *testing.T) {
	cases := map[string]string{
		"jump":           "jump",
		"user@jump":      "jump",
		"user@jump:2222": "jump:2222",
		"a@b c@d":        "b", // 取第一个 token 再剥 user@
	}
	for in, want := range cases {
		if got := jumpAliasOf(in); got != want {
			t.Fatalf("jumpAliasOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// direct-tcpip 载荷须与 x/crypto ssh/tcpip.go channelOpenDirectMsg 字段序一致。
func TestNewForwardAddr(t *testing.T) {
	payload := newForwardAddr("target", 2222)
	var msg struct { // 字段可导出（ssh.Unmarshal 反射 Set 要求），顺序一致即可
		Raddr string
		Rport uint32
		Laddr string
		Lport uint32
	}
	if err := ssh.Unmarshal(payload, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Raddr != "target" || msg.Rport != 2222 || msg.Laddr != "127.0.0.1" || msg.Lport != 0 {
		t.Fatalf("direct-tcpip 载荷不符: %+v", msg)
	}
}

// 移植真相源：ask-ops/common.py:294-310（connect_kwargs 组装）：密钥文件不存在
// 不进链（纯密码场景）；password 命中才进链；顺序 publickey→password 由
// authMethods 组装顺序保证（方法列表即回退链）。
func TestResolveAuth(t *testing.T) {
	dir := t.TempDir()
	confDir := t.TempDir()
	writeConf(t, filepath.Join(confDir, "a.conf"),
		"Host k\n  IdentityFile "+filepath.Join(dir, "real_key")+"\n"+
			"Host nok\n  IdentityFile "+filepath.Join(dir, "missing_key")+"\n"+
			"Host tilde\n  IdentityFile ~/sshkey_tilde\n")
	writeConf(t, filepath.Join(dir, "real_key"), "fake")
	withConfigDir(t, confDir)
	pwDir := t.TempDir()
	writeConf(t, filepath.Join(pwDir, "k"), "pw1\n")
	writeConf(t, filepath.Join(pwDir, "nok"), "pw2")
	withPasswordsDir(t, pwDir)
	withKeyFile(t, filepath.Join(dir, "default_missing"))

	t.Run("密钥存在+密码→两者都进链（先密钥后密码）", func(t *testing.T) {
		kf, haveKey, pw, havePw := resolveAuth(ConfigFor("k"), "k")
		if !haveKey || kf != filepath.Join(dir, "real_key") {
			t.Fatalf("keyFile = %q, haveKey = %v", kf, haveKey)
		}
		if !havePw || pw != "pw1" {
			t.Fatalf("password = %q, havePw = %v", pw, havePw)
		}
	})
	t.Run("密钥文件不存在→不进链（纯密码，防 paramiko 报错语义）", func(t *testing.T) {
		kf, haveKey, _, havePw := resolveAuth(ConfigFor("nok"), "nok")
		if haveKey || kf != "" {
			t.Fatalf("缺失密钥不应进链: %q %v", kf, haveKey)
		}
		if !havePw {
			t.Fatal("密码应命中")
		}
	})
	t.Run("无密码无配置密钥→回退默认密钥路径（存在性为准）", func(t *testing.T) {
		withHome(t, dir)
		withKeyFile(t, "~/.ssh/defkey")
		writeConf(t, filepath.Join(dir, ".ssh", "defkey"), "k")
		kf, haveKey, _, havePw := resolveAuth(ConfigFor("plain"), "plain")
		if !haveKey || kf != filepath.Join(dir, ".ssh", "defkey") {
			t.Fatalf("默认密钥应展开~并命中: %q %v", kf, haveKey)
		}
		if havePw {
			t.Fatal("无密码文件不应命中")
		}
	})
	t.Run("IdentityFile 支持 ~ 展开", func(t *testing.T) {
		home := t.TempDir()
		writeConf(t, filepath.Join(home, "sshkey_tilde"), "k")
		withHome(t, home)
		kf, haveKey, _, _ := resolveAuth(ConfigFor("tilde"), "tilde")
		if !haveKey || kf != filepath.Join(home, "sshkey_tilde") {
			t.Fatalf("= %q %v, want ~ 展开", kf, haveKey)
		}
	})
}

// --- loadSigner ---

func TestLoadSigner(t *testing.T) {
	dir := t.TempDir()
	t.Run("未加密私钥", func(t *testing.T) {
		path := writeKeyPEM(t, dir, false, "")
		signer, err := loadSigner(path, "")
		if err != nil || signer == nil {
			t.Fatalf("loadSigner: %v", err)
		}
	})
	t.Run("加密私钥带口令", func(t *testing.T) {
		path := writeKeyPEM(t, filepath.Join(dir, "enc"), true, "secret")
		signer, err := loadSigner(path, "secret")
		if err != nil || signer == nil {
			t.Fatalf("loadSigner(带口令): %v", err)
		}
	})
	t.Run("加密私钥缺口令→报错", func(t *testing.T) {
		path := writeKeyPEM(t, filepath.Join(dir, "enc2"), true, "secret")
		if _, err := loadSigner(path, ""); err == nil {
			t.Fatal("缺口令应报错")
		}
	})
}

// --- hostKeyCallback（known_hosts 选型：匹配委托 knownhosts；未知→AutoAdd/strict 拒） ---

func TestHostKeyCallback(t *testing.T) {
	home := t.TempDir()
	withHome(t, home)
	kh := filepath.Join(home, ".ssh", "known_hosts")
	key := genHostKey(t)
	key2 := genHostKey(t)
	line := func(h string, k ssh.PublicKey) string {
		return knownhosts.Line([]string{h}, k)
	}
	call := func(cb ssh.HostKeyCallback, host string, k ssh.PublicKey) error {
		return cb(host, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 2223}, k)
	}

	t.Run("文件不存在+非strict→放行并落盘0600", func(t *testing.T) {
		withKnownHosts(t, filepath.Join(home, "none", "known_hosts"))
		withStrictHostKey(t, false)
		cb := hostKeyCallback()
		if err := call(cb, "h:2223", key); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(home, "none", "known_hosts"))
		if err != nil {
			t.Fatal(err)
		}
		if want := line("h:2223", key) + "\n"; string(data) != want {
			t.Fatalf("追加行 = %q, want %q", data, want)
		}
		fi, err := os.Stat(filepath.Join(home, "none", "known_hosts"))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("新文件权限 = %v, want 0600", fi.Mode().Perm())
		}
	})
	t.Run("文件不存在+strict→拒绝", func(t *testing.T) {
		withKnownHosts(t, filepath.Join(home, "kh_strict_missing"))
		withStrictHostKey(t, true)
		if err := call(hostKeyCallback(), "h:2223", key); err == nil {
			t.Fatal("strict 未知 host 应拒绝")
		}
	})
	t.Run("已知 key 匹配→放行", func(t *testing.T) {
		withKnownHosts(t, kh)
		withStrictHostKey(t, false)
		writeConf(t, kh, line("h:2223", key)+"\n")
		if err := call(hostKeyCallback(), "h:2223", key); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("已知 host key 变更→一律拒绝（防 MITM，paramiko load_host_keys 语义）", func(t *testing.T) {
		withKnownHosts(t, kh)
		withStrictHostKey(t, false)
		writeConf(t, kh, line("h:2223", key2)+"\n")
		err := call(hostKeyCallback(), "h:2223", key)
		var ke *knownhosts.KeyError
		if !errors.As(err, &ke) || len(ke.Want) == 0 {
			t.Fatalf("key 变更应报 mismatch（KeyError.Want 非空）: %v", err)
		}
	})
	t.Run("未知 host+已有文件+非strict→放行并追加", func(t *testing.T) {
		withKnownHosts(t, kh)
		withStrictHostKey(t, false)
		writeConf(t, kh, line("other:9999", key)+"\n")
		if err := call(hostKeyCallback(), "newh:2223", key); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(kh)
		if !strings.Contains(string(data), line("newh:2223", key)) {
			t.Fatalf("应追加新行: %q", data)
		}
	})
	t.Run("未知 host+strict→拒绝且不落盘", func(t *testing.T) {
		withKnownHosts(t, kh)
		withStrictHostKey(t, true)
		before, _ := os.ReadFile(kh)
		if err := call(hostKeyCallback(), "strictx:22", key); err == nil {
			t.Fatal("strict 应拒绝")
		}
		after, _ := os.ReadFile(kh)
		if string(before) != string(after) {
			t.Fatal("strict 拒绝时不应写文件")
		}
	})
	t.Run("hashed 已知 host 匹配→放行；key 变更→拒绝", func(t *testing.T) {
		// hashed 形态由 knownhosts.New 的 callback 保证（Normalize("[h]:2223") 形式参与哈希）
		hashed := knownhosts.HashHostname("[h]:2223")
		writeConf(t, kh, hashed+" "+strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))+"\n")
		withKnownHosts(t, kh)
		withStrictHostKey(t, false)
		if err := call(hostKeyCallback(), "h:2223", key); err != nil {
			t.Fatalf("hashed 匹配应放行: %v", err)
		}
		writeConf(t, kh, hashed+" "+strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key2)))+"\n")
		if err := call(hostKeyCallback(), "h:2223", key); err == nil {
			t.Fatal("hashed key 变更应拒绝")
		}
	})
	t.Run("hashed 未知 host → 视为未知走 AutoAdd", func(t *testing.T) {
		hashed := knownhosts.HashHostname("[ghost]:2223")
		writeConf(t, kh, hashed+" "+strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))+"\n")
		withKnownHosts(t, kh)
		withStrictHostKey(t, false)
		if err := call(hostKeyCallback(), "real:2223", key); err != nil {
			t.Fatalf("hashed 未知 host 应 AutoAdd 放行: %v", err)
		}
	})
}

// --- Dial 错误串钉点 ---

// 移植真相源：ask-ops/common.py:344-346：
// f"SSH connect to {host} 超时/失败（>{min(timeout + 5, 30)}s）: {err}"
func TestDialConnectErrorPin(t *testing.T) {
	dir := t.TempDir()
	writeConf(t, filepath.Join(dir, "a.conf"), "Host closed\n  HostName 127.0.0.1\n  Port 1\n")
	withConfigDir(t, dir)
	withHome(t, t.TempDir()) // known_hosts 缺失 → AutoAdd 放行
	withKnownHosts(t, "")
	withStrictHostKey(t, false)
	withKeyFile(t, filepath.Join(dir, "missing_key"))

	_, err := Dial("closed", 1)
	if err == nil {
		t.Fatal("期望连接失败")
	}
	want := "SSH connect to closed 超时/失败（>6s）: dial tcp 127.0.0.1:1: connect: connection refused"
	if err.Error() != want {
		t.Fatalf("= %q\nwant %q", err.Error(), want)
	}
}

// --- 跳板回退边界（评审 Important fix）---
// Python common.py:313-321 语义：仅 _open_jump_channel 抛异常（跳板不可达 /
// OpenChannel 失败）才回退 ssh -W；通道打开后的目标 connect 失败原样传播
// （finally 关跳板、不重拨）。

// startTestJumpServer 进程内 sshd：公钥全收；acceptDirect=false 时拒绝
// direct-tcpip 通道。返回监听地址（127.0.0.1:port）。
func startTestJumpServer(t *testing.T, acceptDirect bool) string {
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
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serveJumpConn(c, config, acceptDirect)
		}
	}()
	t.Cleanup(func() { _ = l.Close(); <-done })
	return l.Addr().String()
}

// serveJumpConn 处理单条跳板连接：完成握手后对 direct-tcpip 通道按
// acceptDirect 接受（持有不读写，目标握手由测试桩接管）或拒绝。
func serveJumpConn(c net.Conn, config *ssh.ServerConfig, acceptDirect bool) {
	sconn, chans, reqs, err := ssh.NewServerConn(c, config)
	if err != nil {
		_ = c.Close()
		return
	}
	defer func() { _ = sconn.Close() }()
	go ssh.DiscardRequests(reqs)
	for newChan := range chans {
		if !acceptDirect {
			_ = newChan.Reject(ssh.Prohibited, "direct-tcpip denied")
			continue
		}
		channel, chanReqs, err := newChan.Accept()
		if err != nil {
			continue
		}
		go ssh.DiscardRequests(chanReqs)
		_ = channel
	}
}

// stubDialHooks 注入目标握手与 ProxyCommand 钩子桩，返回读取桩行为的闭包组。
func stubDialHooks(t *testing.T, targetErr, proxyErr error) (proxyCalled func() bool, targetCalled func() bool) {
	t.Helper()
	proxy := false
	target := false
	origNC, origSP := newClientConnFn, startProxyCommandFn
	newClientConnFn = func(_ net.Conn, _ string, _ *ssh.ClientConfig, _ time.Duration, _ func()) (*ssh.Client, error) {
		target = true
		return nil, targetErr
	}
	startProxyCommandFn = func(_ string, _ string, _ int) (*proxyProc, error) {
		proxy = true
		return nil, proxyErr
	}
	t.Cleanup(func() { newClientConnFn, startProxyCommandFn = origNC, origSP })
	return func() bool { return proxy }, func() bool { return target }
}

// writeJumpConf 写 target→jump(127.0.0.1:port) 的跳板拓扑 conf。
func writeJumpConf(t *testing.T, dir, jumpPort string) {
	t.Helper()
	writeConf(t, filepath.Join(dir, "jump.conf"),
		"Host target\n  ProxyJump jump\n"+
			"Host jump\n  HostName 127.0.0.1\n  Port "+jumpPort+"\n")
}

func TestJumpFallbackBoundary(t *testing.T) {
	dir := t.TempDir()
	withKeyFile(t, writeKeyPEM(t, dir, false, "")) // 跳板 sshd 公钥全收，任一密钥可过
	withKnownHosts(t, "")
	withStrictHostKey(t, false)
	withPasswordsDir(t, t.TempDir())
	withConfigDir(t, dir)

	t.Run("通道打开成功但目标连接失败→不回退、错误直传（钉点外壳保留）", func(t *testing.T) {
		writeJumpConf(t, dir, strings.TrimPrefix(startTestJumpServer(t, true), "127.0.0.1:"))
		proxyCalled, _ := stubDialHooks(t, errors.New("stub target connect failure"), errors.New("stub proxy must not run"))
		_, err := Dial("target", 1)
		if err == nil || !strings.Contains(err.Error(), "stub target connect failure") {
			t.Fatalf("目标连接错误应原样传播: %v", err)
		}
		if !strings.HasPrefix(err.Error(), "SSH connect to target 超时/失败（>6s）: ") {
			t.Fatalf("应保留钉点外壳: %v", err)
		}
		if proxyCalled() {
			t.Fatal("通道已打开，不得回退 ssh -W（目标被二次提交认证的风险）")
		}
	})
	t.Run("OpenChannel 被拒→回退 ssh -W（Python except 分支保持）", func(t *testing.T) {
		writeJumpConf(t, dir, strings.TrimPrefix(startTestJumpServer(t, false), "127.0.0.1:"))
		proxyCalled, targetCalled := stubDialHooks(t, errors.New("stub target must not run"), errors.New("stub proxy subprocess"))
		_, err := Dial("target", 1)
		if err == nil || !strings.Contains(err.Error(), "stub proxy subprocess") {
			t.Fatalf("应走回退并传播回退错误: %v", err)
		}
		if !proxyCalled() {
			t.Fatal("OpenChannel 失败应回退 ssh -W")
		}
		if targetCalled() {
			t.Fatal("通道未打开不应尝试目标握手")
		}
	})
	t.Run("跳板不可达→回退 ssh -W", func(t *testing.T) {
		writeJumpConf(t, dir, "1") // 127.0.0.1:1 连接拒绝
		proxyCalled, targetCalled := stubDialHooks(t, errors.New("stub target must not run"), errors.New("stub proxy subprocess"))
		_, err := Dial("target", 1)
		if err == nil || !strings.Contains(err.Error(), "stub proxy subprocess") {
			t.Fatalf("跳板不可达应回退: %v", err)
		}
		if !proxyCalled() || targetCalled() {
			t.Fatalf("回退应触发且不触碰目标握手: proxy=%v target=%v", proxyCalled(), targetCalled())
		}
	})
}
