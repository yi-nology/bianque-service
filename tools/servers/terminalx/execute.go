// 执行层：terminal-assistant _dispatch/_run_local 的 Go 等价物——按 host 判定
// 分派本地 shell 或 SSH 单命令，session_id 优先走持久会话。exit_code!=0 不是
// 错误（ExecResult 正常返回）；错误只承载超时/sudo/会话/参数/SSH 五类，调用方
// 经 CodeFor 映射错误码（server.py _exec_and_log 的 except 链在 Go 侧的形态）。
//
// Python 语义要点（均有意保留）：
//   - 分派顺序：session_id 优先（不判定 host）→ is_local(host) 本地 shell →
//     空 host 报参数错 → SSH（server.py:98-106）；
//   - 本地执行超时硬编码 5s（Popen + communicate(timeout=5)），timeout 参数
//     只出现在超时错误文案里（server.py:62-70 逐行核实）——超时先杀进程读
//     已产出输出，sudo 提示命中优先于超时判定；
//   - exit_code!=0 正常返回（CommandResult.exit_code 原样上送）；
//   - 本地输出经 universal newlines 归一（text=True 语义，复用 sshx.uniNL）。
//
// 与 CheckHost 的关系：HOST_UNREACHABLE 预检（server.py:119-123）由工具层
// （Task 15）在 Dispatch 之前完成，本层不重复。
//
// 既知差异（均有意为之）：terminal 端本机判定统一用 sshx.IsLocal / 远端统一用
// sshx.Dial（ask-ops 增强版：ssh_config 覆盖、known_hosts 严格模式、跳板），
// 而 terminal Python 的 probe/dial 无 ssh_config 覆盖——两 server 既有收敛，
// 记录在案。
//
// 真相源：terminal-assistant/server.py:49-75、98-153；config.py:39-46。
package terminalx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ExecResult 命令执行结果（CommandResult 等价；ExitCode!=0 不是错误）。
type ExecResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// ErrSessionExpired 会话缺失或已超时的哨兵（Python KeyError 字符串前缀同源，
// 消息由 ExecuteIn 以 "SESSION_EXPIRED: ..." 形态包装）。
var ErrSessionExpired = errors.New("SESSION_EXPIRED")

// errExecutionTimeout 本地超时哨兵（SSH 侧为 sshx.ErrExecTimeout，CodeFor 同判）。
var errExecutionTimeout = errors.New("execution timed out")

// errHostRequired 空 host 参数哨兵（Python ValueError 分支）。
var errHostRequired = errors.New("invalid params")

// parityError 承载 Python 原文错误消息并指向分类哨兵：Error() 恰为 Python
// 消息（供 Task 15 原样上送），Unwrap 供 errors.Is 命中哨兵。
type parityError struct {
	msg    string
	target error
}

func (e *parityError) Error() string { return e.msg }
func (e *parityError) Unwrap() error { return e.target }

// localSniffWait 本地 sudo 嗅探窗口（Python communicate(timeout=5) 硬编码 5s），
// 测试可注入。
var localSniffWait = 5 * time.Second

// execOutputCap 单流输出采集上限（字节）：超过即停采（继续排空防管道背压阻塞子进程），
// 结果尾部挂截断标记。对标 ZCode exec/output-collector 的 inline 预算——Python 对拍实现
// 的 bytes.Buffer 无上限，`yes` 类命令数秒即可耗尽内存（与 Python 的既有差异，有意为之，
// 记录在案）。
var execOutputCap = 1 << 20

// cappedBuffer 带上限的输出缓冲：写满后继续吞字节（恒报告全量写入，子进程永不因
// 写失败阻塞），超出部分丢弃并置 truncated。
type cappedBuffer struct {
	max       int
	buf       bytes.Buffer
	truncated bool
}

func (b *cappedBuffer) String() string { return b.buf.String() }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		n := len(p)
		if n > room {
			b.buf.Write(p[:room])
			b.truncated = true
		} else {
			b.buf.Write(p)
		}
	} else {
		b.truncated = true
	}
	return len(p), nil
}

// truncationMark 截断标记（stdout/stderr 各自独立标注）。
func truncationMark(capBytes int) string {
	return fmt.Sprintf("\n[输出超过单流 %dMB 上限，已截断]", capBytes/(1<<20))
}

// Dispatch 分派执行（_dispatch 等价）：session_id 优先走持久会话；否则按
// IsLocal(host) 本地 shell（/bin/sh -c）或 SSH 单命令（Dial + RunSingle，
// 连接用后即关，Python finally client.close() 语义）。exit_code!=0 不是错误。
//
// 错误分类映射（CodeFor，_exec_and_log except 链同序）：
// ErrSudoPassword→SUDO_PASSWORD_REQUIRED、errExecutionTimeout/ErrExecTimeout→
// EXECUTION_TIMEOUT、ErrSessionExpired→SESSION_EXPIRED、errHostRequired→
// INVALID_PARAMS、"auth" 字样→AUTH_FAILED、其余→SSH_ERROR。
func Dispatch(host, command string, timeout int, sessionID string) (ExecResult, error) {
	if sessionID != "" {
		return DefaultSessions().ExecuteIn(sessionID, command, timeout)
	}
	if sshx.IsLocal(host) {
		return runLocal(command, timeout)
	}
	if host == "" {
		return ExecResult{}, &parityError{msg: "未提供 host；host 现为必填参数", target: errHostRequired}
	}
	conn, err := sshx.Dial(host, sshTimeout())
	if err != nil {
		return ExecResult{}, err
	}
	defer func() { _ = conn.Close() }()
	out, errOut, rc, err := conn.RunSingle(host, command, timeout, true)
	if err != nil {
		return ExecResult{}, err
	}
	return ExecResult{Stdout: out, Stderr: errOut, ExitCode: rc}, nil
}

// runLocal 本机执行（_run_local 等价）：/bin/sh -c 承载命令串，先以
// localSniffWait 硬窗口等待；超窗杀进程读已产出输出，sudo 提示命中 →
// ErrSudoPassword（优先于超时），否则超时错误（消息含 timeout 参数原文，
// 与 Python 文案逐字一致）。未超窗正常返回（rc 可非 0）。
func runLocal(command string, timeout int) (ExecResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), localSniffWait)
	defer cancel()
	stdout, stderr := &cappedBuffer{max: execOutputCap}, &cappedBuffer{max: execOutputCap}
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	// 进程组（批次四十三，对标 ZCode 两阶段杀树的简版）：Setpgid 让 /bin/sh 自成
	// 进程组，超时取消经 Cancel 对负 PGID 整组 SIGKILL——CommandContext 默认只杀
	// sh 本体，管道/后台孙进程会存活成孤儿（与 Python Popen kill 同缺陷，此处为
	// 有意差异，记录在案）。WaitDelay 兜底排空窗口不变。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if pgid, pgidErr := syscall.Getpgid(cmd.Process.Pid); pgidErr == nil {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
		return cmd.Process.Kill()
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// WaitDelay 兜底：kill 掉 /bin/sh 后孙进程会占住输出管道，给 100ms 收尾
	// （Python 二次 communicate(timeout=5) 同为"尽快排空"语义）。
	cmd.WaitDelay = 100 * time.Millisecond
	err := cmd.Run()
	out, errOut := sshx.UniNL(stdout.String()), sshx.UniNL(stderr.String())
	if stdout.truncated {
		out += truncationMark(execOutputCap)
	}
	if stderr.truncated {
		errOut += truncationMark(execOutputCap)
	}
	if err != nil && ctx.Err() != nil {
		// 唯一取消源是嗅探窗口超时：先杀后读，sudo 提示优先于超时（server.py:63-70）
		if sshx.HasSudoPasswordPrompt(out) || sshx.HasSudoPasswordPrompt(errOut) {
			return ExecResult{}, sshx.ErrSudoPassword
		}
		return ExecResult{}, &parityError{
			msg:    fmt.Sprintf("命令执行超时 (%ds): %s", timeout, command),
			target: errExecutionTimeout,
		}
	}
	if err != nil {
		if rc, ok := procExitCode(err); ok {
			return ExecResult{Stdout: out, Stderr: errOut, ExitCode: rc}, nil
		}
		// 启动失败等非命令退出异常（Python Popen OSError → 泛化 SSH_ERROR 族）
		return ExecResult{}, fmt.Errorf("本地执行失败: %v", err)
	}
	return ExecResult{Stdout: out, Stderr: errOut, ExitCode: 0}, nil
}

// procExitCode 提取命令退出码（Popen.returncode 语义）：正常退出即 rc；被信号
// 杀死为 -signum。false 表示非命令退出（启动失败等，Python 异常路径）。
func procExitCode(err error) (int, bool) {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return 0, false
	}
	if rc := ee.ExitCode(); rc != -1 {
		return rc, true
	}
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return -int(ws.Signal()), true
	}
	return -1, true
}

// CodeFor 错误 → terminal-assistant 错误码（_exec_and_log 的 except 链同序：
// sudo → 超时 → 会话 → 参数 → "auth" 字样 → 其余）。nil → ""（成功分支）。
// "auth" 字样判定大小写不敏感（Python err_msg.lower()），Dial 钉点外壳中的
// 底层认证错误可穿透命中。
func CodeFor(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, sshx.ErrSudoPassword):
		return result.CodeSudoPassword
	case errors.Is(err, errExecutionTimeout), errors.Is(err, sshx.ErrExecTimeout):
		return result.CodeExecutionTimeout
	case errors.Is(err, ErrSessionExpired):
		return result.CodeSessionExpired
	case errors.Is(err, errHostRequired):
		return result.CodeInvalidParams
	case strings.Contains(strings.ToLower(err.Error()), "auth"):
		return result.CodeAuthFailed
	default:
		return result.CodeSSHError
	}
}

// sshTimeout SSH 拨号/执行超时（秒）：AIOPS_SSH_TIMEOUT|SSH_TIMEOUT，默认 30
// （config.py:39-42 AliasChoices 语义，前者优先；非法值回退默认）。
func sshTimeout() int {
	for _, key := range []string{"AIOPS_SSH_TIMEOUT", "SSH_TIMEOUT"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				return n
			}
			break // 命中别名但非法：Python pydantic 校验失败即报错，此处回退默认
		}
	}
	return 30
}
