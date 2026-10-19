// 单命令执行：在一条已建连的 Conn 上开 exec session 执行命令字符串（shell
// 语义），返回 stdout/stderr/退出码（terminal-assistant 的执行内核）。sudo 密码嗅探：先以短窗口（5s）等 exit status，
// 超窗后先嗅探已到达的输出是否命中 sudo 密码提示正则（命中 → ErrSudoPassword，
// 避免在密码提示上挂满整个 timeout），未命中才按 timeout 预算继续等待。
//
// 行为契约（消费方依赖）：
//   - 嗅探窗口硬编码 5s（channel.settimeout(5)），与 timeout 参数无关；
//     超窗未命中后总等待预算 = 嗅探窗口 5s + timeout；
//   - 退出码取 channel exit status；无 status（对端关闭未发 exit-status）
//     → rc=-1 且不算错误；
//   - rc!=0 不是错误（CommandResult 正常返回）；
//   - 输出 utf-8 replace 解码（非法字节 → U+FFFD，粒度差异见 utf8Replace）；
//   - 嗅探读的是「已到达的全部输出」。
//
// 与 Batch 的分工：Batch 跑整批（stdout 定界切分、stderr 丢弃）；RunSingle
// 是 terminalx Dispatch/ExecuteIn 的执行核心（stdout/stderr 分离上送）。
//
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
// 消息钉点："timed out"——**仅为文案兼容保留**。判定一律用 errors.Is，禁止按子串判：
// 单命令（此处）与整批（batch.go 的 ErrBatchTimeout，同一哨兵）是同一类超时事实，
// 消费方不该为了两条路径写两次字符串匹配（2026-10-18 收口，见 batch.go 说明）。
var ErrExecTimeout = errors.New("timed out")

// sudoPromptRe sudo 密码提示正则原文。RE2 兼容：仅字面量与 \s\w Perl 类，无回溯结构；
// \w 的 Unicode 语义差异不钉（sudo 提示为 ASCII，中文分支为字面量）。
var sudoPromptRe = regexp.MustCompile(`(?i)\[sudo\]\s+password\s+for\s+\w+|sudo.+密码：|请输入密码`)

// HasSudoPasswordPrompt 检测文本是否命中 sudo 密码提示（re.search 非锚定）。
// terminalx 本地分支与本侧远端嗅探共用同一正则——两侧
// 同源 _has_sudo_password_prompt，此处同构。
func HasSudoPasswordPrompt(text string) bool {
	return sudoPromptRe.MatchString(text)
}

// sudoSniffWait sudo 嗅探窗口，测试可注入。
var sudoSniffWait = 5 * time.Second

// DefaultStreamCap 输出捕获缓冲缺省上界（1MB，滚动尾窗）：执行内核的内存防线
// ——cat 巨型文件这类失控输出不再无界吃内存；超限后保留尾部 3/4 窗口，丢弃量
// 经 Dropped 显式化（Batch 定界切分路径 dropped>0 视为定界错位不可靠→报错；
// RunSingle 路径在流尾补截断提示行）。大产出契约面（scriptx read_files 单文件
// 10MB）经 BatchCap/BatchLocalCap 按批放大。
var DefaultStreamCap int64 = 1 << 20

// syncBuf 并发安全有界字节缓冲：session 的输出拷贝 goroutine 在等待期间持续
// 写入，嗅探窗口内主流程需并发读取。超 cap 滚动丢头部（均摊 O(1)：压缩后回
// 3/4 窗口，再攒 1/4 才触发下次）。
type syncBuf struct {
	mu      sync.Mutex
	cap     int64
	buf     bytes.Buffer
	dropped int64
}

// newSyncBuf 按上界构造（capBytes≤0 取 DefaultStreamCap）。
func newSyncBuf(capBytes int64) *syncBuf {
	if capBytes <= 0 {
		capBytes = DefaultStreamCap
	}
	return &syncBuf{cap: capBytes}
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, err := b.buf.Write(p)
	if b.cap > 0 && b.buf.Len() > int(b.cap) {
		keep := b.cap / 4 * 3
		src := b.buf.Bytes()
		tail := append([]byte(nil), src[len(src)-int(keep):]...)
		b.dropped += int64(len(src) - int(keep))
		b.buf.Reset()
		b.buf.Write(tail)
	}
	return n, err
}

// Dropped 滚动丢弃的头部字节总量。
func (b *syncBuf) Dropped() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dropped
}

func (b *syncBuf) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *syncBuf) String() string { return string(b.Bytes()) }

// waitResult session.Wait 的跨 goroutine 结果（缓冲通道，超时路径回收不阻塞）。
type waitResult struct{ err error }

// streamTruncationNotice 流尾截断提示行（滚动丢头部后的可观察兜底，RunSingle
// 本地/远端共用口径）。
func streamTruncationNotice(dropped int64) []byte {
	return []byte(fmt.Sprintf("\n[bianque] output truncated: dropped %d leading bytes (1MB capture buffer)", dropped))
}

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

	var out, errOut = newSyncBuf(0), newSyncBuf(0)
	session.Stdout, session.Stderr = out, errOut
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
			// 步骤2：不是密码问题，按 timeout 预算继续等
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
	if d := out.Dropped(); d > 0 {
		outBytes = append(outBytes, streamTruncationNotice(d)...)
	}
	if d := errOut.Dropped(); d > 0 {
		errOutBytes = append(errOutBytes, streamTruncationNotice(d)...)
	}
	if errors.Is(waitErr, ErrSudoPassword) || timedOut {
		// channel.close 语义：本地发 CHANNEL_CLOSE 即返回，不等对端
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
		// 对端关闭未发 exit-status：rc=-1，不算错误
		return utf8Replace(outBytes), utf8Replace(errOutBytes), -1, nil
	}
	return utf8Replace(outBytes), utf8Replace(errOutBytes), -1,
		fmt.Errorf("SSH exec to %s failed: %v", host, waitErr)
}
