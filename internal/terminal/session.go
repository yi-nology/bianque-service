// PTY / 远端 shell 会话（批次四百五十五）。
//
// ⭐ 两种传输、同一套会话语义：
//
//	· 本机：creack/pty 起一个本地 shell；
//	· 目标主机：sshx 连过去开一条交互式 shell（等价 `ssh -t host`）。
//
// 渲染层（前端 TerminalView）**完全不变**——这正是「渲染层不认传输层」这条
// 分层纪律的红利。
//
// ⭐ 目标主机的解析在**服务端**：票据签发时由装配面注入的 HostResolver 从会话
// 取主机 ⇒ 客户端无法指定任意主机（那是横向移动面）。
package terminal

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ErrSessionClosed 会话已关闭。
var ErrSessionClosed = errors.New("terminal: 会话已关闭")

// TargetLocal 本机目标（扁鹊服务端 shell）。
const TargetLocal = "local"

// shellConn 会话的传输抽象：本地 PTY 与远端 SSH shell 的共同面。
type shellConn interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Resize(cols, rows int) error
	Close() error
}

// ptyShell 本地 PTY 包装（补 Resize：pty.Setsize 走 ioctl TIOCSWINSZ）。
type ptyShell struct{ f *os.File }

func (p *ptyShell) Read(b []byte) (int, error)  { return p.f.Read(b) }
func (p *ptyShell) Write(b []byte) (int, error) { return p.f.Write(b) }
func (p *ptyShell) Close() error                { return p.f.Close() }
func (p *ptyShell) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	return pty.Setsize(p.f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// remoteShell 远端 SSH 交互式 shell 包装。
type remoteShell struct {
	sess  *sshx.ShellSession
	conn  *sshx.Conn
	mu    sync.Mutex
	alive bool
}

func (r *remoteShell) Read(b []byte) (int, error)  { return r.sess.Read(b) }
func (r *remoteShell) Write(b []byte) (int, error) { return r.sess.Write(b) }
func (r *remoteShell) Resize(cols, rows int) error {
	return r.sess.Resize(cols, rows)
}

func (r *remoteShell) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.alive {
		return nil
	}
	r.alive = false
	err := r.sess.Close()
	if r.conn != nil {
		_ = r.conn.Close()
	}
	return err
}

// Session 一条终端会话（本机或目标主机）。
type Session struct {
	id string

	mu       sync.Mutex
	shell    shellConn
	cmd      *exec.Cmd
	dec      utf8Stream
	lastUsed time.Time
	closed   bool
	exitCode int
	exited   bool

	// onOutput 输出回调（**已解码的文本**）。
	onOutput func(text string)
	// onExit 进程/会话结束回调（退出码）。
	onExit func(code int)

	closeOnce sync.Once
	done      chan struct{}
}

// startLocalPTY 起一条本机 PTY 会话。
func startLocalPTY(id, shell string, cols, rows int, onOutput func(string), onExit func(int)) (*Session, error) {
	if shell == "" {
		shell = defaultShell()
	}
	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	s := newSession(id, &ptyShell{f: f}, cmd, onOutput, onExit)
	go s.readLoop()
	go s.waitLoop()
	return s, nil
}

// startRemoteShell 起一条目标主机的 SSH 交互式 shell 会话。
func startRemoteShell(id, host string, cols, rows int, onOutput func(string), onExit func(int)) (*Session, error) {
	conn, err := sshx.Dial(host, 15)
	if err != nil {
		return nil, err
	}
	sh, err := conn.NewShell(cols, rows)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	s := newSession(id, &remoteShell{sess: sh, conn: conn, alive: true}, nil, onOutput, onExit)
	go s.readLoop()
	go s.remoteWaitLoop()
	return s, nil
}

// newSession 组装会话（两种传输共用）。
func newSession(id string, shell shellConn, cmd *exec.Cmd, onOutput func(string), onExit func(int)) *Session {
	return &Session{
		id:       id,
		shell:    shell,
		cmd:      cmd,
		lastUsed: time.Now(),
		onOutput: onOutput,
		onExit:   onExit,
		done:     make(chan struct{}),
	}
}

// readLoop 读输出 → 增量解码 → 回调。
func (s *Session) readLoop() {
	buf := make([]byte, 8192)
	for {
		n, err := s.shell.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			s.mu.Lock()
			text := s.dec.decode(chunk)
			s.mu.Unlock()
			if text != "" && s.onOutput != nil {
				s.onOutput(text)
			}
		}
		if err != nil {
			break
		}
	}
	// 收尾：把残余的半个字符吐出来（不滞留）。
	s.mu.Lock()
	tail := s.dec.flush()
	s.mu.Unlock()
	if tail != "" && s.onOutput != nil {
		s.onOutput(tail)
	}
}

// waitLoop 等本机进程退出 → 回调退出码。
func (s *Session) waitLoop() {
	err := s.cmd.Wait()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	s.finish(code)
}

// remoteWaitLoop 等远端会话结束 → 回调退出码。
func (s *Session) remoteWaitLoop() {
	code := 0
	if rs, ok := s.shell.(*remoteShell); ok {
		if err := rs.sess.Wait(); err != nil {
			code = -1
		}
	}
	s.finish(code)
}

// finish 收口（退出码 + 回调，只执行一次）。
func (s *Session) finish(code int) {
	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return
	}
	s.exited = true
	s.exitCode = code
	s.mu.Unlock()
	if s.onExit != nil {
		s.onExit(code)
	}
}

// Write 写入用户输入（终端按键）。
func (s *Session) Write(data []byte) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	sh := s.shell
	s.lastUsed = time.Now()
	s.mu.Unlock()
	_, err := sh.Write(data)
	return err
}

// Resize 调整终端尺寸（列/行）。
func (s *Session) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	sh := s.shell
	s.lastUsed = time.Now()
	s.mu.Unlock()
	return sh.Resize(cols, rows)
}

// IdleFor 空闲时长（自最后一次输入/尺寸调整起算）。
func (s *Session) IdleFor(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Sub(s.lastUsed)
}

// ExitCode 退出码（未退出为 0，exited=false）。
func (s *Session) ExitCode() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode, s.exited
}

// Close 关闭会话（杀进程 + 关 PTY / 关 SSH 会话）。
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		sh := s.shell
		s.mu.Unlock()
		if sh != nil {
			_ = sh.Close()
		}
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		// ⭐ done 可能为 nil（未经构造的会话，例如回收路径上的占位条目）
		// —— close(nil) 会 panic。closeOnce 保证只执行一次，这里做 nil 守卫。
		if s.done != nil {
			close(s.done)
		}
	})
}

// Done 会话结束信号。
func (s *Session) Done() <-chan struct{} { return s.done }

// defaultShell 从环境推导默认 shell（回落 /bin/bash）。
func defaultShell() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/bash"
}
