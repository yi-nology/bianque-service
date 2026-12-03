// 交互式 shell 会话判据（批次四百五十五，阶段四）。
//
// ⭐ 真起一个 **SSH 服务端**（x/crypto/ssh）——不 mock 协议层：交互式 shell 的
// 真坑全在协议细节里（pty-req 的行列参数顺序、shell 请求的时序、window-change
// 的尺寸回传、stderr 是否并入 PTY），mock 掉就等于没测。
//
// @vitest-environment jsdom
package sshx

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// testSSHServer 测试用 SSH 服务端。
type testSSHServer struct {
	addr         string
	clientKeyPEM []byte
	stop         func()
}

// startTestSSHServer 起一个测试 SSH 服务端：接受单个公钥、回显数据、应答
// pty-req/shell/window-change。
func startTestSSHServer(t *testing.T) *testSSHServer {
	t.Helper()

	// 主机密钥（服务端身份）。
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成主机密钥失败：%v", err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatalf("主机签名器失败：%v", err)
	}

	// 客户端密钥（放 ssh_config 的 IdentityFile）。
	clientPub, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成客户端密钥失败：%v", err)
	}
	clientSSHPub, err := ssh.NewPublicKey(clientPub)
	if err != nil {
		t.Fatalf("客户端公钥转换失败：%v", err)
	}
	privBlock, err := ssh.MarshalPrivateKey(clientPriv, "")
	if err != nil {
		t.Fatalf("序列化客户端私钥失败：%v", err)
	}
	clientPEM := pem.EncodeToMemory(privBlock)
	clientKeyPath := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(clientKeyPath, clientPEM, 0o600); err != nil {
		t.Fatalf("写客户端私钥失败：%v", err)
	}

	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), clientSSHPub.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("未知公钥")
		},
	}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败：%v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveTestSSHConn(c, cfg)
		}
	}()

	return &testSSHServer{
		addr:         ln.Addr().String(),
		clientKeyPEM: clientPEM,
		stop:         func() { _ = ln.Close() },
	}
}

// serveTestSSHConn 一条测试连接：session 通道 + 应答 + 回显。
func serveTestSSHConn(c net.Conn, cfg *ssh.ServerConfig) {
	sconn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		_ = c.Close()
		return
	}
	defer func() { _ = sconn.Close() }()
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "只支持 session")
			continue
		}
		ch, requests, err := newCh.Accept()
		if err != nil {
			continue
		}
		go func(reqs <-chan *ssh.Request) {
			for req := range reqs {
				switch req.Type {
				case "pty-req", "shell", "window-change", "env":
					_ = req.Reply(true, nil)
				default:
					_ = req.Reply(false, nil)
				}
			}
		}(requests)
		go func(ch ssh.Channel) {
			defer func() { _ = ch.Close() }()
			buf := make([]byte, 4096)
			for {
				n, err := ch.Read(buf)
				if n > 0 {
					if _, werr := ch.Write(buf[:n]); werr != nil {
						return
					}
				}
				if err != nil {
					if err != io.EOF {
						return
					}
					return
				}
			}
		}(ch)
	}
}

// writeSSHConfig 写一份 ssh_config 并指到测试服务端；返回配置目录。
func (s *testSSHServer) writeSSHConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(keyPath, s.clientKeyPEM, 0o600); err != nil {
		t.Fatalf("写密钥失败：%v", err)
	}
	host, port, err := net.SplitHostPort(s.addr)
	if err != nil {
		t.Fatalf("拆地址失败：%v", err)
	}
	conf := fmt.Sprintf("Host testhost\n  HostName %s\n  Port %s\n  User tester\n  IdentityFile %s\n", host, port, keyPath)
	// ⚠️ 配置目录只认 *.conf 后缀（平台注入的凭证文件命名口径）。
	if err := os.WriteFile(filepath.Join(dir, "testhost.conf"), []byte(conf), 0o600); err != nil {
		t.Fatalf("写 ssh_config 失败：%v", err)
	}
	return dir
}

func TestNewShell交互式会话数据双向通(t *testing.T) {
	srv := startTestSSHServer(t)
	defer srv.stop()

	confDir := srv.writeSSHConfig(t)
	t.Setenv("BQ_SSH_CONFIG_DIR", confDir)
	// known_hosts 指到不存在的路径 ⇒ 走 AutoAdd（严格模式会拒未知主机）。
	t.Setenv("AIOPS_SSH_KNOWN_HOSTS", filepath.Join(t.TempDir(), "known_hosts"))
	t.Setenv("AIOPS_SSH_STRICT_HOST_KEY", "0")

	conn, err := Dial("testhost", 10)
	if err != nil {
		t.Fatalf("拨号失败：%v", err)
	}
	defer func() { _ = conn.Close() }()

	sh, err := conn.NewShell(100, 30)
	if err != nil {
		t.Fatalf("开交互式会话失败：%v", err)
	}
	defer func() { _ = sh.Close() }()

	// 写 → 读（服务端回显）。
	if _, err := sh.Write([]byte("hello-shell\n")); err != nil {
		t.Fatalf("写入失败：%v", err)
	}
	buf := make([]byte, 64)
	type readResult struct {
		n   int
		err error
	}
	ch := make(chan readResult, 1)
	go func() {
		n, err := sh.Read(buf)
		ch <- readResult{n, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("读取失败：%v", r.err)
		}
		if !bytes.Contains(buf[:r.n], []byte("hello-shell")) {
			t.Fatalf("回显内容不对：%q", buf[:r.n])
		}
	case <-time.After(8 * time.Second):
		t.Fatal("读回显超时（服务端未收到或未回数据）")
	}
}

func TestNewShell窗口尺寸变更(t *testing.T) {
	srv := startTestSSHServer(t)
	defer srv.stop()

	confDir := srv.writeSSHConfig(t)
	t.Setenv("BQ_SSH_CONFIG_DIR", confDir)
	t.Setenv("AIOPS_SSH_KNOWN_HOSTS", filepath.Join(t.TempDir(), "known_hosts"))

	conn, err := Dial("testhost", 10)
	if err != nil {
		t.Fatalf("拨号失败：%v", err)
	}
	defer func() { _ = conn.Close() }()

	sh, err := conn.NewShell(80, 24)
	if err != nil {
		t.Fatalf("开会话失败：%v", err)
	}
	defer func() { _ = sh.Close() }()

	if err := sh.Resize(120, 40); err != nil {
		t.Fatalf("改窗口尺寸失败：%v", err)
	}
	// 非法尺寸应被忽略（不报错、不 panic）。
	if err := sh.Resize(0, 0); err != nil {
		t.Fatalf("非法尺寸应被忽略：%v", err)
	}
}

func TestNewShell未连接时报错(t *testing.T) {
	var c *Conn
	if _, err := c.NewShell(80, 24); err == nil {
		t.Fatal("未建立连接时应报错")
	}
}
