// 交互式 shell 会话（批次四百五十五，阶段四：页面终端·目标主机）。
//
// ⭐ 为什么加在这里：sshx 是本仓的 **SSH 执行内核**（terminal-assistant 的执行核心
// 就是它）。交互式会话（开 PTY + 起 shell + 改窗口大小）与它已有的「跑一条命令」
// 是同一套连接、同一套凭据解析、同一套跳板/代理逻辑——另起一套等于把跳板支持、
// 密钥认证、ProxyCommand 全都重写一遍（且必然漏）。
//
// 本文件**不引入任何仓内依赖**（sshx 保持叶子库：零 internal 导入 ⇒ 可被
// internal/terminal 复用而不产生层级反向链）。
//
// ⭐ 与「跑一条命令」的差别：ExecOne 跑完就退；本会话**长期存在**、双向流式
// （stdin 写、stdout 读、窗口尺寸可变）⇒ 对应 `ssh -t host` 的交互体验。
package sshx

import (
	"errors"
	"io"

	"golang.org/x/crypto/ssh"
)

// ErrNoConn 连接未建立。
var ErrNoConn = errors.New("sshx: 连接未建立")

// ShellSession 交互式 shell 会话（PTY 已分配）。
type ShellSession struct {
	sess   *ssh.Session
	stdin  io.WriteCloser
	stdout io.Reader
}

// NewShell 在既有连接上开一条交互式 shell 会话（开 PTY + 起 shell）。
//
// ⭐ stderr 刻意**不单独取管道**：分配了 PTY 时对端把 stderr 并进同一个 PTY
// ⇒ 读 stdout 即得全部输出（与真终端行为一致）。若单独取 stderr 管道，
// 交互式提示信息会走另一条通道，前端只读 stdout 就会丢提示。
//
// @param cols/rows 初始窗口尺寸（0=用对端缺省）
func (c *Conn) NewShell(cols, rows int) (*ShellSession, error) {
	if c == nil || c.client == nil {
		return nil, ErrNoConn
	}
	sess, err := c.client.NewSession()
	if err != nil {
		return nil, err
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	// RequestPty(term, h, w, modes)：h=行数、w=列数（注意与直觉相反）。
	w, h := cols, rows
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	if err := sess.RequestPty("xterm-256color", h, w, modes); err != nil {
		_ = sess.Close()
		return nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	if err := sess.Shell(); err != nil {
		_ = sess.Close()
		return nil, err
	}
	return &ShellSession{sess: sess, stdin: stdin, stdout: stdout}, nil
}

// Write 写用户输入（按键序列）。
func (s *ShellSession) Write(p []byte) (int, error) { return s.stdin.Write(p) }

// Read 读对端输出。
func (s *ShellSession) Read(p []byte) (int, error) { return s.stdout.Read(p) }

// Resize 调整远端窗口尺寸（列/行）。
func (s *ShellSession) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	return s.sess.WindowChange(rows, cols)
}

// Close 关闭会话（远端 shell 随之退出）。
func (s *ShellSession) Close() error {
	if s == nil || s.sess == nil {
		return nil
	}
	return s.sess.Close()
}

// Wait 等待远端命令/会话结束（返回退出码或错误）。
func (s *ShellSession) Wait() error {
	if s == nil || s.sess == nil {
		return ErrNoConn
	}
	return s.sess.Wait()
}
