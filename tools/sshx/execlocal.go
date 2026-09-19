// 本地批量执行：ask-ops ssh_exec_batch 的 local 分支——本机 subprocess 直跑
// 路径，ask-ops 工具本机路径的执行核心。host 是否走本地由调用方 IsLocal 判定
// （Python is_local(host) 分支在调用方），SSH 远程分支属后续任务。
//
// 失败可观测性：rc!=0 且 stdout 为空且 stderr 非空时，把 stderr（strip 后截
// 300 字节）作为 "[exit=N] ..." 注入对应位置，避免静默失败被误判为"无数据"；
// 超时/执行异常补空串但不中断批处理。
//
// 与 Python 的既知差异（均有意为之，钉点范围外）：
//   - stderr 截断按字节（Python err[:300] 按字符；中文截断边界不钉）；
//   - stdout/stderr 含非法 UTF-8 时原样保留（Python text=True strict 解码失败
//     走 except → 空串；实际运维命令输出均为文本）；
//   - 换行按 text=True 的 universal newlines 归一（\r\n、\r → \n，本侧显式复刻）；
//   - shell 退出但孙进程占住输出管道时，本侧经 WaitDelay（100ms）提前收尾并按
//     shell 自身退出码结算（Python text=True 的 communicate 会等到管道 EOF，
//     超预算时按 TimeoutExpired → 空串；daemonize 类命令非常规路径，未钉）。
//
// 真相源：ask-ops/common.py:249-286（ssh_exec_batch 签名与 local 分支）。
package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// clock 单调时钟源（Python time.monotonic 等价；time.Now 含单调读数，
// Sub 走单调时钟），测试可注入假时钟驱动预算消耗。
var clock = time.Now

// warnf 失败可观测性 warning（Python _log.warning 默认 stderr 兜底等价），
// 测试可注入捕获。
var warnf = log.Printf

// execLocal 单条命令执行入口（可注入，测试隔离真实进程/时钟）。默认实现 execOne。
var execLocal = execOne

// execOne Python subprocess.run(c, shell=True, capture_output=True, text=True,
// timeout=...) 等价：/bin/sh -c 承载命令串，stdout/stderr 独立捕获；超时经
// context SIGKILL 终止 shell（subprocess.run 超时同样只 kill 直接子进程，
// 不杀进程组）。返回 (stdout, stderr, error)：
//   - nil：rc==0；*exec.ExitError：命令已退出（含 rc!=0 与自身被信号杀死，
//     等价 Python returncode，见 pyReturnCode）；
//   - 本函数自身超时触发的 kill 以 context.DeadlineExceeded 包装返回
//     （subprocess.TimeoutExpired 等价），供调用方区分超时与其他异常。
func execOne(c string, timeout time.Duration) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", c)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// WaitDelay 兜底：超时 kill 掉 /bin/sh 后，孙进程（如 sleep）会继承并占住
	// stdout/stderr 管道，Wait 默认排空管道会一直阻塞到孙进程退出，导致超时
	// 条目吞掉后续预算（Python subprocess.run 超时路径 kill 后直接 wait，
	// 不再排空管道，立即返回 TimeoutExpired）。此处给 100ms 余量收尾管道。
	cmd.WaitDelay = 100 * time.Millisecond
	err := cmd.Run()
	out, errOut := UniNL(stdout.String()), UniNL(stderr.String())
	if err != nil && ctx.Err() != nil {
		// 唯一取消源是本次超时：Run 失败且 ctx 已 done → TimeoutExpired 等价。
		return out, errOut, fmt.Errorf("%w: %v", context.DeadlineExceeded, err)
	}
	return out, errOut, err
}

// UniNL universal newlines（Python text=True）：\r\n、\r 归一为 \n。导出供
// terminalx 本地分支共用（server.py _run_local text=True 同语义）。
func UniNL(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// pyReturnCode 提取命令退出码，等价 Python Popen.returncode：正常退出即 rc；
// 被信号杀死为 -signum（Go ExitCode 对信号统一返回 -1，需经 WaitStatus 还原）。
// 超时触发的 kill 已被 execOne 包装为 DeadlineExceeded（ExitError 不在解包链上），
// 不会在此误提取为负 returncode。第二个返回值 false 表示非命令退出（启动失败/
// 超时等，Python 侧对应异常路径）。
func pyReturnCode(err error) (int, bool) {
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

// cutBytes 截前 n 字节（Python err[:300] 按字符，按任务钉点放宽为字节，
// 中文截断边界不钉）。
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// BatchLocal 在本机批量执行 shell 命令，返回与 cmds 等长的 stdout 结果切片。
// host 参数仅用于日志；本函数不做 is_local 判定（调用方负责）。
//
// 预算语义（Python 逐字对齐）：总 deadline = min(timeout*len(cmds), 60) 秒，
// 自首条命令启动时刻起算（共享时钟，非逐条重置）；每条独立超时 =
// min(timeout, max(剩余预算, 1.0)) 秒——剩余 < 1s 时由 1s 底预算兜底
// （总墙钟可超出总 deadline，Python 同）。timeout ≤ 0 时总预算 ≤ 0，
// 全部条目直接补空串（Python elapsed >= deadline 分支）。
//
// 结果映射：rc==0 → stdout 原样；rc!=0 且 stdout strip 为空且 stderr 非空 →
// "[exit=N] " + stderr(strip 后截 300 字节)；其余 rc!=0 → stdout 原样；
// 超时（TimeoutExpired 等价）或任何其他执行异常 → 空串，不中断后续命令。
// 结果条数恒等于输入条数；空 cmds 返回 nil。
//
// 移植真相源：ask-ops/common.py:249-286（local 分支）。
func BatchLocal(host string, cmds []string, timeout int) []string {
	if len(cmds) == 0 {
		return nil
	}
	budget := int64(timeout) * int64(len(cmds))
	if budget > 60 {
		budget = 60
	}
	total := time.Duration(budget) * time.Second
	start := clock()
	results := make([]string, 0, len(cmds))
	for _, c := range cmds {
		remaining := total - clock().Sub(start)
		if remaining <= 0 {
			// Python: results.extend([""] * (len(commands) - len(results))); break
			for len(results) < len(cmds) {
				results = append(results, "")
			}
			break
		}
		cmdTimeout := min(time.Duration(timeout)*time.Second, max(remaining, time.Second))
		out, errOut, err := execLocal(c, cmdTimeout)
		rc, exited := pyReturnCode(err)
		switch {
		case err == nil:
			results = append(results, out)
		case exited && rc != 0:
			// Python: if r.returncode != 0 and not out.strip() and err
			if strings.TrimSpace(out) == "" {
				if e := strings.TrimSpace(errOut); e != "" {
					out = fmt.Sprintf("[exit=%d] %s", rc, cutBytes(e, 300))
				}
			}
			results = append(results, out)
		default:
			if errors.Is(err, context.DeadlineExceeded) {
				warnf("local cmd timed out after %.1fs: %q", cmdTimeout.Seconds(), c)
			} else {
				warnf("local cmd failed: %q: %v", c, err)
			}
			results = append(results, "")
		}
	}
	return results
}
