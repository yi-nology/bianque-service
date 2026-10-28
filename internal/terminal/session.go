// PTY 会话（批次四百五十五）：本机 shell 的生命周期与字节搬运。
//
// 分层纪律（照 octop 最值得抄的一条）：**渲染层不认传输层**——本文件只管
// 「字节进 / 字节出 / 尺寸变 / 进程退」，不知道前端是 xterm 还是别的。
package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"
)

// Session 一条本机 PTY 会话。
type Session struct {
	id string

	mu       sync.Mutex
	file     *os.File
	cmd      *exec.Cmd
	dec      utf8Stream
	lastUsed time.Time
	closed   bool
	exitCode int
	exited   bool

	// onOutput 输出回调（**已解码的文本**）。由服务端注入，前端通道无关。
	onOutput func(text string)
	// onExit 进程退出回调（退出码；被信号杀死为负值）。
	onExit func(code int)

	closeOnce sync.Once
	done      chan struct{}
}

// ErrSessionClosed 会话已关闭。
var ErrSessionClosed = errors.New("terminal: 会话已关闭")

// startPTY 启动一条本机 PTY 会话。
//
// shell 缺省从 $SHELL 推导，回落 /bin/bash（Windows 无 PTY ⇒ 调用方须先判平台）。
func startPTY(id, shell string, cols, rows int, onOutput func(string), onExit func(int)) (*Session, error) {
	if shell == "" {
		shell = defaultShell()
	}
	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	s := &Session{
		id:       id,
		file:     f,
		cmd:      cmd,
		lastUsed: time.Now(),
		onOutput: onOutput,
		onExit:   onExit,
		done:     make(chan struct{}),
	}
	go s.readLoop()
	go s.waitLoop()
	return s, nil
}

// readLoop 读 PTY 输出 → 增量解码 → 回调。
func (s *Session) readLoop() {
	buf := make([]byte, 8192)
	for {
		n, err := s.file.Read(buf)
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
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
				// 读错误按退出处理（PTY 关闭时的 EBADF 属正常收尾）。
			}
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

// waitLoop 等进程退出 → 回调退出码。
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
	s.mu.Lock()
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
	f := s.file
	s.lastUsed = time.Now()
	s.mu.Unlock()
	_, err := f.Write(data)
	return err
}

// Resize 调整终端尺寸（列/行）。
func (s *Session) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrSessionClosed
	}
	s.lastUsed = time.Now()
	return pty.Setsize(s.file, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// IdleFor 空闲时长（自最后一次输入/尺寸调整起算）。
func (s *Session) IdleFor(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Sub(s.lastUsed)
}

// ExitCode 进程退出码（未退出为 0，exited=false）。
func (s *Session) ExitCode() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode, s.exited
}

// Close 关闭会话（杀进程 + 关 PTY）。
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		f := s.file
		s.mu.Unlock()
		if f != nil {
			_ = f.Close()
		}
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		// ⭐ done 可能为 nil（未经 startPTY 构造的会话，例如回收路径上的占位条目）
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
