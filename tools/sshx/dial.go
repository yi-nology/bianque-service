// SSH 拨号：ask-ops ssh_exec_batch 的 remote 分支连接建立部分——ssh_config
// 解析（ConfigFor）→ 认证链组装（publickey→password 回退链）→ known_hosts
// 校验（AutoAdd/Reject 语义）→ 直连 / 跳板 direct-tcpip 通道 / ssh -W
// ProxyCommand 回退，连接全程硬超时 min(timeout+5, 30)s（AO 防冻结语义）。
//
// 实现口径：
//   - 认证链仅含 ssh_config 密钥与凭证密码（不做 ssh-agent/~/.ssh 默认密钥
//     探测；bianque 凭证平面下足够，方法列表顺序即回退链 publickey→password）。
//   - 超时干净终止：直连用 conn deadline、跳板/ProxyCommand 用 goroutine+回收。
//   - known_hosts AutoAdd 始终 append 落盘（0600）。
//   - 跳板递归 Dial 会处理跳板自身的 ProxyJump；bianque 部署为单层跳板。
//
// 错误串钉点：Dial 失败 → "SSH connect to %s 超时/失败（>%ds）: %v"
// （%d = min(timeout+5,30)）。
package sshx

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Conn 一条 SSH 连接。非并发 Close；Batch 可并发（各用独立 exec session）。
//
// 会话收口规约：通道级 Close（session.Close / ch.Close）只发送 CHANNEL_CLOSE
// 包，不解阻塞本地 Wait/Run——x/crypto (*channel).Close 不拆本地状态，本地
// 解阻塞只发生在对端关闭或连接级 dropAll。超时路径一律后台 reaper
// （go func(){ _ = session.Close(); <-done }()）+ 连接级收口（conn.Close/
// Invalidate 触发 dropAll），不得在预算到期后同步 <-done（RunSingle/Batch/
// RunArgv/Alive 均循此模式）。
type Conn struct {
	client *ssh.Client
	// owned 随 Conn 一并回收的辅助资源：跳板 Conn（递归 Dial 产物，可嵌套
	// 自带更深资源）/ ssh -W ProxyCommand 子进程。
	owned []io.Closer
}

// Close 关闭连接及随行的跳板连接 / ProxyCommand 子进程：先目标、后辅助
// （目标连接的通道跑在跳板之上，关闭顺序不可倒置）。
func (c *Conn) Close() error {
	var err error
	if c.client != nil {
		err = c.client.Close()
	}
	for _, o := range c.owned {
		_ = o.Close()
	}
	return err
}

// batch.go 错误分类用类型别名（x/crypto 会话退出错误，rc!=0 不算失败）。
type (
	sshExitError        = ssh.ExitError
	sshExitMissingError = ssh.ExitMissingError
)

// 环境来源可注入 var。
var keyFileFn = func() string {
	return orEnv("AIOPS_SSH_KEY_PATH", "~/.ssh/id_rsa")
}
var userFn = func() string { return os.Getenv("AIOPS_SSH_USER") }
var passphraseFn = func() string { return os.Getenv("AIOPS_SSH_PASSPHRASE") }
var knownHostsFn = func() string {
	return orEnv("AIOPS_SSH_KNOWN_HOSTS", "~/.ssh/known_hosts")
}
var strictHostKeyFn = func() bool {
	switch strings.ToLower(os.Getenv("AIOPS_SSH_STRICT_HOST_KEY")) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func orEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// expandUser 用户目录展开子集：仅处理 "~" 与 "~/..." 前缀。
func expandUser(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~"+string(filepath.Separator)) && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := homeFn()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}

// hardTimeout 连接硬超时：min(timeout+5, 30)s。
func hardTimeout(timeout int) time.Duration {
	return time.Duration(min(timeout+5, 30)) * time.Second
}

// jumpAliasOf 取 ProxyJump 第一段并剥 "user@" 前缀（跳板别名，供 ConfigFor/
// PasswordFor 查跳板凭证）。空白串返回 ""。
func jumpAliasOf(proxyJump string) string {
	fields := strings.Fields(proxyJump)
	if len(fields) == 0 {
		return ""
	}
	tok := fields[0]
	if _, after, ok := strings.CutLast(tok, "@"); ok {
		return after
	}
	return tok
}

// forwardChannelMsg direct-tcpip 通道打开载荷。
type forwardChannelMsg struct {
	raddr string
	rport uint32
	laddr string
	lport uint32
}

func newForwardAddr(host string, port int) []byte {
	return ssh.Marshal(forwardChannelMsg{
		raddr: host, rport: uint32(port), laddr: "127.0.0.1", lport: 0,
	})
}

// resolveAuth 认证链决策（纯逻辑）：keyFile = ConfigFor 密钥或
// AIOPS_SSH_KEY_PATH（默认 ~/.ssh/id_rsa），~ 展开后文件存在才进链
// ；password =
// PasswordFor(host) 命中才进链。
func resolveAuth(cfg HostCfg, host string) (keyFile string, haveKey bool, password string, havePassword bool) {
	kf := cfg.KeyFile
	if kf == "" {
		kf = keyFileFn()
	}
	kf = expandUser(kf)
	if kf != "" {
		if fi, err := os.Stat(kf); err == nil && !fi.IsDir() {
			keyFile, haveKey = kf, true
		}
	}
	if pw, ok := PasswordFor(host); ok {
		password, havePassword = pw, true
	}
	return keyFile, haveKey, password, havePassword
}

// authMethods 认证方法回退链：publickey 在前、password 在后。密钥解析失败返回错误。
func authMethods(cfg HostCfg, host string) ([]ssh.AuthMethod, error) {
	keyFile, haveKey, password, havePassword := resolveAuth(cfg, host)
	var methods []ssh.AuthMethod
	if haveKey {
		signer, err := loadSigner(keyFile, passphraseFn())
		if err != nil {
			return nil, err
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if havePassword {
		methods = append(methods, ssh.Password(password))
	}
	return methods, nil
}

// loadSigner 读私钥：未加密直接解析；加密且配置了口令（AIOPS_SSH_PASSPHRASE）
// 则带口令解析，否则透传 PassphraseMissingError。
func loadSigner(path, passphrase string) (ssh.Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err == nil {
		return signer, nil
	}
	var miss *ssh.PassphraseMissingError
	if errors.As(err, &miss) && passphrase != "" {
		return ssh.ParsePrivateKeyWithPassphrase(data, []byte(passphrase))
	}
	return nil, err
}

// dialUser 目标用户名：ssh_config User → AIOPS_SSH_USER → 当前系统用户
// 。
func dialUser(cfg HostCfg) string {
	if u := cfg.User; u != "" {
		return u
	}
	if u := userFn(); u != "" {
		return u
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

// hostKeyCallback known_hosts 校验。
func hostKeyCallback() ssh.HostKeyCallback {
	file := expandUser(knownHostsFn())
	strict := strictHostKeyFn()
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if _, err := os.Stat(file); err != nil {
			// 文件不存在 = 空库：strict 全拒（RejectPolicy），否则 AutoAdd
			if strict {
				return fmt.Errorf("server '%s' not found in known_hosts", hostname)
			}
			return autoAddHostKey(file, hostname, key)
		}
		base, err := knownhosts.New(file)
		if err != nil {
			return err // 解析失败 → 拒
		}
		err = base(hostname, remote, key)
		if err == nil {
			return nil
		}
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) && len(ke.Want) == 0 {
			// 未知 host（含 hashed 库未命中）：strict 拒 / AutoAdd 放行
			if strict {
				return fmt.Errorf("server '%s' not found in known_hosts", hostname)
			}
			return autoAddHostKey(file, hostname, key)
		}
		// key mismatch（Want 非空）/ revoked / 其他 → 一律拒（防 MITM）。错误带修复
		// 指路：目标机重装/容器重建等合法主机密钥轮换会持续全链采集阻断，裸 knownhosts
		// 错误串无处置引导（实弹 2026-10-11：被测体容器重建后六专家全灭，报告只有
		// 「key mismatch」——运维不知道该清部署机 known_hosts 旧条目）。%w 包装保持
		// errors.As(*knownhosts.KeyError) 可解（调用方/测试语义不变）。
		return fmt.Errorf("%w（主机密钥与 known_hosts 不符，安全防护拒绝连接；若目标机重装/重建过属合法密钥轮换，在部署机执行 ssh-keygen -R '%s' 清除旧条目后重试）", err, hostname)
	}
}

// autoAddHostKey 未知 host key 以 knownhosts line 格式（hostnames keytype
// base64）追加进 known_hosts（0600）。落盘失败降级放行，不因写失败中断连接。
func autoAddHostKey(file, hostname string, key ssh.PublicKey) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		warnf("known_hosts auto-add skipped: %v", err)
		return nil
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		warnf("known_hosts auto-add failed: %v", err)
		return nil
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(knownhosts.Line([]string{hostname}, key) + "\n"); err != nil {
		warnf("known_hosts auto-add failed: %v", err)
	}
	return nil
}

// ErrAuthFailed SSH 认证失败哨兵：消费方一律 errors.Is 判定，**不得**回退到错误文本匹配。
//
// 为什么需要它（生产者侧修，消费者侧受益）：golang.org/x/crypto/ssh 只为「服务端尚未
// 认证」导出了 ssh.ErrNoAuth，而客户端握手认证彻底失败的形态
// "ssh: unable to authenticate, attempted methods [...], no supported methods remain"
// （client_auth.go:154）**没有对应哨兵**——消费方拿不到类型，只能对错误串做子串判定。
// 旧实现 terminalx.CodeFor 用裸 strings.Contains(lower(错误串), "auth") 兜底，那会把
// 任何恰好含 "auth" 子串的错误判成 AUTH_FAILED（命令输出片段、主机名、路径都算），
// 并进而污染审计归类。判定收在生产者这一处，各消费方各自 errors.Is，误判面不再外溢。
var ErrAuthFailed = errors.New("ssh auth failed")

// authError 携带原错误文本并指向 ErrAuthFailed：错误串**逐字不变**（Dial 的错误串是
// 钉点，消费方与 e2e 断言依赖它），只把判定面从文本换成 error 链。与 terminalx 的
// parityError 同构。
type authError struct{ msg string }

func (e *authError) Error() string { return e.msg }
func (e *authError) Unwrap() error { return ErrAuthFailed }

// WrapAuth 给一条**已判定为认证失败**的错误挂上 ErrAuthFailed 哨兵，错误文本逐字保留。
// 出口：Dial（生产路径）。测试与将来的其他 SSH 通道用它在包外构造等价错误——
// 消费方（CodeFor 等）只认哨兵，不再看文本。
func WrapAuth(err error) error {
	if err == nil {
		return nil
	}
	return &authError{msg: err.Error()}
}

// isAuthErr 认证失败判定：ssh.ErrNoAuth 走 errors.Is；x/crypto 未给哨兵的那条形态按
// **完整定语** "unable to authenticate" 匹配——刻意不用裸 "auth" 子串（那正是本哨兵
// 要消灭的判定形态：命令输出与主机名里的 "auth" 会把它误命中）。
func isAuthErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ssh.ErrNoAuth) {
		return true
	}
	return strings.Contains(err.Error(), "unable to authenticate")
}

// Dial 建立到 host 的 SSH 连接：ConfigFor 解析 → 认证链 → known_hosts 校验
// → 直连或经跳板（ProxyJump 非空：先递归 Dial 跳板，开 direct-tcpip 通道，其上建目标连接；失败回退 ssh -W 子进程）。
// 连接全程硬超时 min(timeout+5, 30)s。
//
// 错误串钉点："SSH connect to %s 超时/失败（>%ds）: %v"。认证失败时错误串不变，
// 额外挂 ErrAuthFailed 哨兵供 errors.Is 判定（见上）。
func Dial(host string, timeout int) (*Conn, error) {
	hard := hardTimeout(timeout)
	client, owned, err := dialHost(host, hard)
	if err != nil {
		msg := fmt.Sprintf("SSH connect to %s 超时/失败（>%ds）: %v",
			host, int(hard/time.Second), err)
		if isAuthErr(err) {
			return nil, &authError{msg: msg}
		}
		return nil, errors.New(msg)
	}
	return &Conn{client: client, owned: owned}, nil
}

// newClientConnFn / startProxyCommandFn 可注入钩子（默认真实实现），测试桩定
// 目标握手结果、断言回退路径是否被触发。
var (
	newClientConnFn     = newClientConnHard
	startProxyCommandFn = startProxyCommand
)

// dialHost 连接建立本体（错误未经包装，由 Dial 统一加钉点外壳）。
func dialHost(host string, hard time.Duration) (*ssh.Client, []io.Closer, error) {
	cfg := ConfigFor(host)
	hostname := cfg.Hostname
	if hostname == "" {
		hostname = host
	}
	port := cfg.Port
	if port == 0 {
		port = 22
	}
	auth, err := authMethods(cfg, host)
	if err != nil {
		return nil, nil, err
	}
	clientCfg := &ssh.ClientConfig{
		User:            dialUser(cfg),
		Auth:            auth,
		HostKeyCallback: hostKeyCallback(),
	}
	addr := net.JoinHostPort(hostname, strconv.Itoa(port))

	if cfg.ProxyJump == "" {
		client, err := dialDirect(addr, clientCfg, hard)
		return client, nil, err
	}

	// 跳板优先 direct-tcpip 通道（跳板凭证含密码时 BatchMode ssh
	// 无法输密码）。回退边界：仅跳板不可达
	// （Dial 失败）或 OpenChannel 失败才回退 ssh -W ProxyCommand；通道打开后
	// 的目标 connect 失败原样传播（finally 关跳板、不重拨）——避免目标被二次
	// 提交认证（fail2ban/锁定风险）、防冻结预算被消费两次、回退错误掩盖真因。
	jumpAlias := jumpAliasOf(cfg.ProxyJump)
	if jumpAlias == "" {
		return nil, nil, fmt.Errorf("empty proxyjump %q", cfg.ProxyJump)
	}
	jumpConn, jerr := Dial(jumpAlias, 10) // 跳板探活硬编码 10s
	if jerr == nil {
		ch, in, cerr := jumpConn.client.OpenChannel("direct-tcpip", newForwardAddr(hostname, port))
		if cerr == nil {
			go ssh.DiscardRequests(in) // 通道上的全局请求须排空防阻塞
			client, terr := newClientConnFn(chanConn{ch: ch}, addr, clientCfg, hard,
				func() { _ = jumpConn.client.Close() })
			if terr == nil {
				// 递归 Conn 可能自带嵌套跳板/ProxyCommand 资源，并入本 Conn 生命周期
				return client, []io.Closer{jumpConn}, nil
			}
			_ = jumpConn.Close() // 目标 connect 失败关跳板
			return nil, nil, terr
		}
		_ = jumpConn.Close() // OpenChannel 失败：关跳板 → 回退
	}
	pp, perr := startProxyCommandFn(cfg.ProxyJump, hostname, port)
	if perr != nil {
		return nil, nil, perr
	}
	client, cerr := newClientConnFn(pp, addr, clientCfg, hard, func() { _ = pp.Close() })
	if cerr != nil {
		_ = pp.Close()
		return nil, nil, cerr
	}
	return client, []io.Closer{pp}, nil
}

// dialDirect 直连：TCP 拨号 + 握手共享 hard 硬超时（conn deadline 承载，
// 握手完成即清除，后续会话不受限）。
func dialDirect(addr string, cfg *ssh.ClientConfig, hard time.Duration) (*ssh.Client, error) {
	conn, err := net.DialTimeout("tcp", addr, hard)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(hard))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	_ = conn.SetDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return ssh.NewClient(c, chans, reqs), nil
}

// newClientConnHard 无 deadline 能力载体（跳板通道 / ProxyCommand 管道）上的
// 硬超时：goroutine 承载握手，超时触发 unblock（关跳板 / 杀子进程）解除阻塞。
func newClientConnHard(conn net.Conn, addr string, cfg *ssh.ClientConfig, hard time.Duration, unblock func()) (*ssh.Client, error) {
	type res struct {
		c   *ssh.Client
		err error
	}
	done := make(chan res, 1)
	go func() {
		c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
		if err != nil {
			done <- res{nil, err}
			return
		}
		done <- res{ssh.NewClient(c, chans, reqs), nil}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			_ = conn.Close()
			return nil, r.err
		}
		return r.c, nil
	case <-time.After(hard):
		unblock()
		<-done // unblock 后 goroutine 必然返回，缓冲通道不阻塞
		_ = conn.Close()
		return nil, errors.New("timeout")
	}
}

// loopbackAddr 装饰性地址。
type loopbackAddr struct{}

func (loopbackAddr) Network() string { return "tcp" }
func (loopbackAddr) String() string  { return "127.0.0.1:0" }

// chanConn 把 ssh.Channel 适配成 net.Conn（deadline 无承载，no-op——硬超时由
// newClientConnHard 的 goroutine 路径保证）。
type chanConn struct{ ch ssh.Channel }

func (c chanConn) Read(p []byte) (int, error)       { return c.ch.Read(p) }
func (c chanConn) Write(p []byte) (int, error)      { return c.ch.Write(p) }
func (c chanConn) Close() error                     { return c.ch.Close() }
func (c chanConn) LocalAddr() net.Addr              { return loopbackAddr{} }
func (c chanConn) RemoteAddr() net.Addr             { return loopbackAddr{} }
func (c chanConn) SetDeadline(time.Time) error      { return nil }
func (c chanConn) SetReadDeadline(time.Time) error  { return nil }
func (c chanConn) SetWriteDeadline(time.Time) error { return nil }

// proxyProc ssh -W ProxyCommand 回退子进程，
// 同时充当握手载体 net.Conn（deadline no-op，硬超时经 unblock=Close）。
type proxyProc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr bytes.Buffer
	once   sync.Once
}

func (p *proxyProc) Read(b []byte) (int, error)       { return p.stdout.Read(b) }
func (p *proxyProc) Write(b []byte) (int, error)      { return p.stdin.Write(b) }
func (p *proxyProc) LocalAddr() net.Addr              { return loopbackAddr{} }
func (p *proxyProc) RemoteAddr() net.Addr             { return loopbackAddr{} }
func (p *proxyProc) SetDeadline(time.Time) error      { return nil }
func (p *proxyProc) SetReadDeadline(time.Time) error  { return nil }
func (p *proxyProc) SetWriteDeadline(time.Time) error { return nil }

// Close 关 stdin、杀子进程并回收（幂等）。
func (p *proxyProc) Close() error {
	p.once.Do(func() {
		_ = p.stdin.Close()
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		_ = p.cmd.Wait()
	})
	return nil
}

// startProxyCommand 启动 ssh -W 打洞子进程（参数面见 ssh CLI 语义）
// （ConnectTimeout/KeepAlive 防跳板链路半开挂死）。argv 直 exec 不经 shell——host/
// proxyJump 即使混入 shell 元字符也不会被解释（2026-09-22 安全批，原 /bin/sh -c 拼接）。
func startProxyCommand(proxyJump, targetHost string, targetPort int) (*proxyProc, error) {
	cmd := exec.Command("ssh",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=5",
		"-o", "ServerAliveCountMax=2",
		"-o", "StrictHostKeyChecking=accept-new",
		"-W", net.JoinHostPort(targetHost, strconv.Itoa(targetPort)),
		proxyJump,
	)
	p := &proxyProc{cmd: cmd}
	var err error
	if p.stdin, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if p.stdout, err = cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	cmd.Stderr = &p.stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return p, nil
}
