// 本地批量执行：本机 shell 直跑路径（ask-ops 工具本机路径的执行核心）。host
// 是否走本地由调用方 IsLocal 判定（本地/远程分支的分工在调用方）。
//
// 失败可观测性：rc!=0 且 stdout 为空且 stderr 非空时，把 stderr（strip 后截
// 300 字节）作为 "[exit=N] ..." 注入对应位置，避免静默失败被误判为"无数据"；
// 超时/执行异常补空串但不中断批处理（带状态变体 BatchLocalStatus 保留超时
// 条目的部分输出并逐条标注超时）。
//
// 实现口径：
//   - stderr 截断按字节（中文截断边界不钉）；
//   - stdout/stderr 含非法 UTF-8 时原样保留（实际运维命令输出均为文本）；
//   - 换行归一（\r\n、\r → \n）；
//   - shell 退出但孙进程占住输出管道时，经 WaitDelay（100ms）提前收尾并按
//     shell 自身退出码结算（daemonize 类命令非常规路径，未钉）。
package sshx

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/oekit/pkg/contextx"
)

// clock 单调时钟源（time.Now 含单调读数，Sub 走单调时钟），测试可注入假时钟
// 驱动预算消耗。
var clock = time.Now

// warnf 失败可观测性 warning（默认 stderr 兜底），测试可注入捕获。
var warnf = log.Printf

// execLocal 单条命令执行入口（可注入，测试隔离真实进程/时钟）。默认实现 execOne；
// capBytes 为该条输出捕获上界（滚动尾窗，≤0 取 DefaultStreamCap）。
var execLocal = execOne

// BatchRunDeps 批执行策略缝（测试注入点；nil 字段 = 生产默认 IsLocal/Dial/
// RandomDelimiter）。工具面的可注入执行器（askops/scriptx）经 ExecBatchVia 共享
// 内核：缝在调用点取值，包级 var 的测试热替换即时生效——单源不牺牲注入点。
type BatchRunDeps struct {
	IsLocal func(host string) bool
	Dial    func(host string, timeout int) (*Conn, error)
	Delim   func() (string, error)
}

// ExecBatch 本地/SSH 批执行单源（sysprobe/upgradeassessor 此前的同构私有副本
// 收敛，2026-10-03 复用批）：零缝生产形态 = ExecBatchVia(BatchRunDeps{}, …, 0)。
// local → BatchLocal；remote → Dial+Batch。错误外壳钉点
// "SSH batch to %s failed: %w"（连接失败可观察口径，两消费方 e2e 同断言）。
func ExecBatch(host string, cmds []string, timeout int) ([]string, error) {
	return ExecBatchVia(BatchRunDeps{}, host, cmds, timeout, 0)
}

// ExecBatchVia 带策略缝与捕获上界的批执行内核：local → BatchLocal(Cap)、
// remote → Dial+Batch(Cap)（capBytes≤0 取缺省捕获缓冲；与 BatchLocal≡
// BatchLocalCap(0)、Batch≡BatchCap(0) 同源等价）。%w 外壳与历史 %v 文案逐字
// 同形，另获 errors.Is/As 解包能力。
func ExecBatchVia(d BatchRunDeps, host string, cmds []string, timeout int, capBytes int64) ([]string, error) {
	isLocal := d.IsLocal
	if isLocal == nil {
		isLocal = IsLocal
	}
	if isLocal(host) {
		if capBytes <= 0 {
			return BatchLocal(host, cmds, timeout), nil
		}
		return BatchLocalCap(host, cmds, timeout, capBytes), nil
	}
	delimFn := d.Delim
	if delimFn == nil {
		delimFn = RandomDelimiter
	}
	delim, err := delimFn()
	if err != nil {
		return nil, err
	}
	dial := d.Dial
	if dial == nil {
		dial = Dial
	}
	conn, err := dial(host, timeout)
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %w", host, err)
	}
	defer func() { _ = conn.Close() }()
	if capBytes <= 0 {
		return conn.Batch(host, cmds, timeout, delim)
	}
	return conn.BatchCap(host, cmds, timeout, delim, capBytes)
}

// capString 有界缓冲输出 + 丢弃量流尾提示（capBuffer 并入 syncBuf 后的同契约
// 封装：String 本体不带提示，这里按 Dropped 补挂——与原 capBuffer.String 逐字节同形）。
func capString(b *syncBuf) string {
	s := UniNL(b.String())
	if d := b.Dropped(); d > 0 {
		s += UniNL(string(streamTruncationNotice(d)))
	}
	return s
}

// execOne 单条命令执行：/bin/sh -c 承载命令串，stdout/stderr 独立捕获；超时
// 经 context SIGKILL 终止 shell（只 kill 直接子进程，不杀进程组）。返回
// (stdout, stderr, error)：
//   - nil：rc==0；*exec.ExitError：命令已退出（含 rc!=0 与自身被信号杀死，
//     见 exitCode）；
//   - 本函数自身超时触发的 kill 以 context.DeadlineExceeded 包装返回，
//     供调用方区分超时与其他异常。
func execOne(c string, timeout time.Duration, capBytes int64) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stdout, stderr := newSyncBuf(capBytes), newSyncBuf(capBytes)
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", c)
	// 进程组隔离（2026-12-13 超时孙进程泄漏修）：CommandContext 缺省只 kill
	// /bin/sh，`log show --last 24h | grep ...` 这类管道/后台孙进程会在超时后
	// 继续跑——实弹见多次重试后累积多个 log show，拖 IO 且污染下一轮采集。
	// Setpgid 后按负 pid 杀整组；ESRCH=已退出（正常竞态）不报错。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// WaitDelay 兜底：超时 kill 掉 /bin/sh 后，孙进程（如 sleep）会继承并占住
	// stdout/stderr 管道，Wait 默认排空管道会一直阻塞到孙进程退出，导致超时
	// 条目吞掉后续预算。此处给 100ms 余量收尾管道。
	cmd.WaitDelay = 100 * time.Millisecond
	err := cmd.Run()
	out, errOut := capString(stdout), capString(stderr)
	if err != nil && ctx.Err() != nil {
		// 唯一取消源是本次超时：Run 失败且 ctx 已 done → TimeoutExpired 等价。
		return out, errOut, fmt.Errorf("%w: %v", context.DeadlineExceeded, err)
	}
	return out, errOut, err
}

// UniNL 换行归一：\r\n、\r 归一为 \n。导出供 terminalx 本地分支共用。
func UniNL(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// ExitCode 提取命令退出码（导出：terminalx 等工具面同语义复用）：正常退出即 rc；被信号杀死为 -signum（Go ExitCode
// 对信号统一返回 -1，需经 WaitStatus 还原——与 POSIX shell 的 128+n 口径不同，
// 沿用负号标记信号死亡的既定契约）。超时触发的 kill 已被 execOne 包装为
// DeadlineExceeded（ExitError 不在解包链上），不会在此误提取为负值。
// 第二个返回值 false 表示非命令退出（启动失败/超时等）。
func ExitCode(err error) (int, bool) {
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

// cutBytes 截前 n 字节（中文截断边界不钉）。
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// BatchLocal 在本机批量执行 shell 命令，返回与 cmds 等长的 stdout 结果切片。
// host 参数仅用于日志；本函数不做 is_local 判定（调用方负责）。
//
// 预算语义：总 deadline = min(timeout*len(cmds), 60) 秒，
// 自首条命令启动时刻起算（共享时钟，非逐条重置）；每条独立超时 =
// min(timeout, max(剩余预算, 1.0)) 秒——剩余 < 1s 时由 1s 底预算兜底
// （总墙钟可超出总 deadline）。timeout ≤ 0 时总预算 ≤ 0，全部条目直接补空串。
//
// 结果映射：rc==0 → stdout 原样；rc!=0 且 stdout strip 为空且 stderr 非空 →
// "[exit=N] " + stderr(strip 后截 300 字节)；其余 rc!=0 → stdout 原样；
// 超时（TimeoutExpired 等价）或任何其他执行异常 → 空串（带状态变体
// BatchLocalStatusCap 保留部分输出并逐条标注超时），不中断后续命令。
// 结果条数恒等于输入条数；空 cmds 返回 nil。捕获缓冲上界 DefaultStreamCap。
func BatchLocal(host string, cmds []string, timeout int) []string {
	return BatchLocalCap(host, cmds, timeout, 0)
}

// BatchLocalCap BatchLocal 的捕获缓冲上界变体（≤0 取 DefaultStreamCap）——
// scriptx read_files（单文件 10MB 契约）按 readFileCap×N+slack 放大。
func BatchLocalCap(host string, cmds []string, timeout int, capBytes int64) []string {
	outs, timedOut := BatchLocalStatusCap(host, cmds, timeout, capBytes)
	for i := range outs {
		if timedOut[i] {
			outs[i] = "" // 既有契约：超时条目空串（部分输出仅 Status 口径保留）
		}
	}
	return outs
}

// BatchLocalStatus BatchLocal 的带状态变体（缺省捕获缓冲上界）。
func BatchLocalStatus(host string, cmds []string, timeout int) ([]string, []bool) {
	return BatchLocalStatusCap(host, cmds, timeout, 0)
}

// BatchLocalStatusCap BatchLocal 的带状态变体：超时条目保留已收部分输出（可为
// 空串）并以布尔切片逐条标注（含预算耗尽未执行的尾部条目），供
// run_readonly_command 的 timed_out 形态；其余结果映射与 BatchLocal 一致。
// 整批总预算与远程 Batch 一致：min(timeout*len(cmds), 60) 秒。
func BatchLocalStatusCap(host string, cmds []string, timeout int, capBytes int64) ([]string, []bool) {
	return batchLocalStatus(host, cmds, timeout, 0, capBytes)
}

// BatchLocalStatusBudget BatchLocalStatusCap 的总预算形参变体（缺省捕获缓冲）：
// maxTotalSec ≤0 取 60——变更类执行（run_approved_command）放开 60s 硬顶用。
func BatchLocalStatusBudget(host string, cmds []string, timeout, maxTotalSec int) ([]string, []bool) {
	return batchLocalStatus(host, cmds, timeout, maxTotalSec, 0)
}

// batchLocalStatus 带状态批量执行内核：totalSec 为整批总墙钟上界（≤0 取 60），
// capBytes ≤0 取缺省捕获缓冲。
func batchLocalStatus(host string, cmds []string, timeout, totalSec int, capBytes int64) ([]string, []bool) {
	if len(cmds) == 0 {
		return nil, nil
	}
	if totalSec <= 0 {
		totalSec = 60
	}
	budget := int64(timeout) * int64(len(cmds))
	if budget > int64(totalSec) {
		budget = 60
	}
	total := time.Duration(budget) * time.Second
	start := clock()
	results := make([]string, 0, len(cmds))
	timedOut := make([]bool, 0, len(cmds))
	for _, c := range cmds {
		remaining := total - clock().Sub(start)
		if remaining <= 0 {
			// 预算耗尽：剩余条目全部补空串并标注超时（未执行）
			for len(results) < len(cmds) {
				results = append(results, "")
				timedOut = append(timedOut, true)
			}
			break
		}
		cmdTimeout := min(time.Duration(timeout)*time.Second, max(remaining, time.Second))
		out, errOut, err := execLocal(c, cmdTimeout, capBytes)
		rc, exited := ExitCode(err)
		switch {
		case err == nil:
			results = append(results, out)
			timedOut = append(timedOut, false)
		case exited && rc != 0:
			// rc!=0 且 stdout 空：注入 stderr 摘要
			if strings.TrimSpace(out) == "" {
				if e := strings.TrimSpace(errOut); e != "" {
					out = fmt.Sprintf("[exit=%d] %s", rc, cutBytes(e, 300))
				}
			}
			results = append(results, out)
			timedOut = append(timedOut, false)
		default:
			if contextx.IsTimeout(err) {
				warnf("local cmd timed out after %.1fs: %q", cmdTimeout.Seconds(), c)
				// 部分输出保留（Status 口径）；BatchLocal 包装层回退空串
				results = append(results, out)
				timedOut = append(timedOut, true)
			} else {
				warnf("local cmd failed: %q: %v", c, err)
				results = append(results, "")
				timedOut = append(timedOut, false)
			}
		}
	}
	return results, timedOut
}
