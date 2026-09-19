// 单命令执行：terminal-assistant SSHPool._run_command 的 Go 等价物——在一条
// 已建连的 Conn 上开 exec session 执行命令字符串（shell 语义），返回
// stdout/stderr/退出码。sudo 密码嗅探：先以短窗口（5s）等 exit status，
// 超窗后先嗅探已到达的输出是否命中 sudo 密码提示正则（命中 → ErrSudoPassword，
// 避免在密码提示上挂满整个 timeout），未命中才按 timeout 预算继续等待。
//
// Python 语义要点（均有意保留）：
//   - 嗅探窗口硬编码 5s（channel.settimeout(5)），与 timeout 参数无关；
//     超窗未命中后总等待预算 = 嗅探窗口 5s + timeout（Python 二次
//     recv_exit_status 前重设 settimeout(timeout) 同序）；
//   - 退出码取 channel exit status；无 status（对端关闭未发 exit-status）
//     → rc=-1 且不算错误（paramiko recv_exit_status 返回 None 的等价承载，
//     任务契约钉点：Python 该处 exit_code=None，Go 侧以 -1 表达）；
//   - rc!=0 不是错误（CommandResult 正常返回）；
//   - 输出 utf-8 replace 解码（非法字节 → U+FFFD，粒度差异见 utf8Replace）；
//   - 嗅探读的是「已到达的全部输出」（Python 每侧至多一次 recv(8192)，本侧
//     缓冲累积后并发读——超集，判定方向一致，既知差异属增强）。
//
// 与 Batch 的分工：Batch 跑整批（stdout 定界切分、stderr 丢弃）；RunSingle
// 是 terminalx Dispatch/ExecuteIn 的执行核心（stdout/stderr 分离上送）。
//
// 真相源：terminal-assistant/ssh_pool.py:271-310（_run_command）、:24-42
// （sudo 正则与 SudoPasswordError）。
package sshx

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
)

// ErrSudoPassword 命令因等待 sudo 密码而挂起（嗅探命中后的哨兵，调用方映射
// SUDO_PASSWORD_REQUIRED）。
var ErrSudoPassword = errors.New("sudo password required")

// ErrExecTimeout 命令超出等待预算仍未退出（调用方映射 EXECUTION_TIMEOUT）。
// 消息钉点：Python SSH 分支超时由 socket.timeout 逃逸、str(e)="timed out"。
var ErrExecTimeout = errors.New("timed out")

// sudoPromptRe sudo 密码提示正则原文（terminal-assistant/ssh_pool.py:24-29，
// re.IGNORECASE → (?i)）。RE2 兼容：仅字面量与 \s\w Perl 类，无回溯结构；
// \w 的 Unicode 语义差异不钉（sudo 提示为 ASCII，中文分支为字面量）。
var sudoPromptRe = regexp.MustCompile(`(?i)\[sudo\]\s+password\s+for\s+\w+|sudo.+密码：|请输入密码`)

// HasSudoPasswordPrompt 检测文本是否命中 sudo 密码提示（re.search 非锚定）。
// terminalx 本地分支（server.py:67）与本侧远端嗅探共用同一正则——Python 两侧
// 同源 _has_sudo_password_prompt，此处同构。
func HasSudoPasswordPrompt(text string) bool {
	return sudoPromptRe.MatchString(text)
}

// sudoSniffWait sudo 嗅探窗口（Python channel.settimeout(5) 硬编码），测试可注入。
var sudoSniffWait = 5 * time.Second

// syncBuf 并发安全字节缓冲：session 的输出拷贝 goroutine 在等待期间持续写入，
// 嗅探窗口内主流程需并发读取（Python recv_ready()/recv_stderr_ready() 非阻塞
// 读的等价承载）。
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *syncBuf) String() string { return string(b.Bytes()) }

// waitResult session.Wait 的跨 goroutine 结果（缓冲通道，超时路径回收不阻塞）。
type waitResult struct{ err error }

// RunSingle 在 Conn 上开 exec session 执行 command（远端 shell 语义），返回
// (stdout, stderr, rc, err)。sudoSniff=true 时先等 sudoSniffWait 窗口：
// 超窗嗅探输出命中 sudo 提示 → ErrSudoPassword（rc=-1）；未命中按 timeout
// 继续等待，超预算 → ErrExecTimeout。rc：exit status；无 status 或超时 → -1。
// rc!=0 不是错误。输出 utf-8 replace。
//
// 错误串钉点：会话/执行失败 → "SSH exec to %s failed: %v"（与 Batch 外壳同族）。
func (c *Conn) RunSingle(host string, command string, timeout int, sudoSniff bool) (stdout, stderr string, rc int, err error) {
	session, err := c.client.NewSession()
	if err != nil {
		return "", "", -1, fmt.Errorf("SSH exec to %s failed: %v", host, err)
	}
	defer func() { _ = session.Close() }()

	var out, errOut syncBuf
	session.Stdout, session.Stderr = &out, &errOut
	if err := session.Start(command); err != nil {
		return "", "", -1, fmt.Errorf("SSH exec to %s failed: %v", host, err)
	}

	done := make(chan waitResult, 1)
	go func() { done <- waitResult{session.Wait()} }()

	timedOut := false
	waitErr := func() error {
		if !sudoSniff {
			select {
			case r := <-done:
				return r.err
			case <-time.After(time.Duration(timeout) * time.Second):
				timedOut = true
				return nil
			}
		}
		// 步骤1：短窗口先嗅探 sudo 密码提示（sudo 提示会在几毫秒内输出，5s 足够）
		select {
		case r := <-done:
			return r.err
		case <-time.After(sudoSniffWait):
			if HasSudoPasswordPrompt(out.String()) || HasSudoPasswordPrompt(errOut.String()) {
				return ErrSudoPassword
			}
			// 步骤2：不是密码问题，按 timeout 预算继续等（Python settimeout(timeout) 同序）
			select {
			case r := <-done:
				return r.err
			case <-time.After(time.Duration(timeout) * time.Second):
				timedOut = true
				return nil
			}
		}
	}()

	outBytes, errOutBytes := out.Bytes(), errOut.Bytes()
	if errors.Is(waitErr, ErrSudoPassword) || timedOut {
		// 对齐 Python channel.close() 语义：本地发 CHANNEL_CLOSE 即返回，不等对端
		// （sshd 要等命令退出才回 close，同步等会把 sudo/超时判定拖满整个命令时长；
		// Wait 残留至对端退出后自然回收，缓冲已快照、后台写入由锁保护）。
		go func() {
			_ = session.Close()
			<-done
		}()
		if errors.Is(waitErr, ErrSudoPassword) {
			return utf8Replace(outBytes), utf8Replace(errOutBytes), -1, ErrSudoPassword
		}
		return utf8Replace(outBytes), utf8Replace(errOutBytes), -1, ErrExecTimeout
	}
	if waitErr == nil {
		return utf8Replace(outBytes), utf8Replace(errOutBytes), 0, nil
	}
	var exitErr *sshExitError
	if errors.As(waitErr, &exitErr) {
		return utf8Replace(outBytes), utf8Replace(errOutBytes), exitErr.ExitStatus(), nil
	}
	var missingErr *sshExitMissingError
	if errors.As(waitErr, &missingErr) {
		// 对端关闭未发 exit-status：rc=-1，不算错误（paramiko exit_status=None 语义）
		return utf8Replace(outBytes), utf8Replace(errOutBytes), -1, nil
	}
	return utf8Replace(outBytes), utf8Replace(errOutBytes), -1,
		fmt.Errorf("SSH exec to %s failed: %v", host, waitErr)
}
