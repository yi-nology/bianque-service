// 远程批量执行：ask-ops ssh_exec_batch 的 remote 分支——单 exec channel 上串行
// 跑整批命令（组装 `"{cmd}\necho {delim}"` 以 \n join 的脚本），按定界符切分
// stdout 还原逐命令输出。host 是否走本地由调用方 IsLocal 判定（与 BatchLocal
// 的分工同 Python is_local(host) 分支）。
//
// Python 语义要点（均有意保留）：
//   - 远端 stderr 静默丢弃（Python 仅 _log.debug）、rc!=0 不算错误（不查
//     exit status，命令自身用 `command -v` 等守卫兜底）；
//   - 碰撞检测在 try 块外：错误串不带 "SSH batch to %s failed" 外壳；
//   - stdout/stderr utf-8 replace 解码（非法字节 → U+FFFD；与 Python 的替换
//     粒度差异见 utf8Replace 注释）；
//   - exec_command(timeout=total_deadline) 在 paramiko 是逐次读的 socket 超时
//     （慢速滴流可无限续命），Go 侧为整批总墙钟 budget = min(timeout*len, 60)s
//     ——更严格，防冻结目标一致。
//
// 既知差异：paramiko 每次调用新建/关闭 SSHClient，本侧 Conn 由 Dial 持有、
// 调用方负责 Close（接口契约拆分 Dial/Batch 所需）。
//
// 真相源：ask-ops/common.py:249-286（签名/空列表）、:288-289（脚本组装）、
// :347-354（exec 与错误外壳）、:361-373（split/碰撞/补空/lstrip）。
package sshx

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// BatchDelim ask-ops 固定批处理定界符（scriptx 后续传随机值，参数化入口见
// (*Conn).Batch 的 delimiter 形参）。
const BatchDelim = "__AIOPS_BATCH_DELIM__"

// buildBatchScript 组装远端批处理脚本：每条命令后追加 echo DELIM，以 \n join。
// Python: "\n".join(f"{c}\necho {delimiter}" for c in commands)；空列表 → ""。
func buildBatchScript(cmds []string, delimiter string) string {
	parts := make([]string, 0, len(cmds))
	for _, c := range cmds {
		parts = append(parts, c+"\necho "+delimiter)
	}
	return strings.Join(parts, "\n")
}

// splitBatchOut 按定界符切分原始 stdout 并还原逐命令结果：
// 段数 > n+1 → 碰撞错误（错误串与 Python 逐字节一致，含 host；
// 不带 "SSH batch to" 外壳——Python 该 raise 在 try 块外）；段数 < n →
// 补 ""；每段 strings.TrimLeft 换行（Python lstrip("\n")），截取前 n 段。
func splitBatchOut(raw, delimiter, host string, n int) ([]string, error) {
	parts := strings.Split(raw, delimiter)
	if len(parts) > n+1 {
		return nil, fmt.Errorf(
			"SSH batch delimiter collision: a command's output contained the delimiter "+
				"'%s', results unreliable (host=%s)", delimiter, host)
	}
	for len(parts) < n {
		parts = append(parts, "")
	}
	out := make([]string, 0, n)
	for _, p := range parts[:n] {
		out = append(out, strings.TrimLeft(p, "\n"))
	}
	return out, nil
}

// utf8Replace Python .decode("utf-8", errors="replace") 等价：非法 UTF-8 字节
// 序列替换为 U+FFFD。既知差异（评审 Minor #1，行为接受）：Python 按每个非法
// 子序列替换一个 U+FFFD，Go strings.ToValidUTF8 按每段连续非法字节 run 替换
// 一个——连续多字节非法序列的替换个数可能更少（b"\xff\xff" Python 得 2 个、
// Go 得 1 个）；运维输出均为文本，定界符切分不受影响。
func utf8Replace(b []byte) string {
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

// Batch 在一条 SSH 连接上批量执行 cmds，返回与 cmds 等长的 stdout 切片（顺序
// 一致）。host 仅用于错误串（原始入参形态）；delimiter 参数化（ask-ops 传
// BatchDelim）；timeout 为单命令预算，总预算 min(timeout*len(cmds), 60) 秒。
// 远端 rc!=0 与远端 stderr 均不算错误（Python 语义）；空 cmds 返回 nil。
//
// 错误串钉点：会话/执行失败 → "SSH batch to %s failed: %v"；定界符碰撞 →
// "SSH batch delimiter collision: ..."（无外壳，见 splitBatchOut）。
func (c *Conn) Batch(host string, cmds []string, timeout int, delimiter string) ([]string, error) {
	if len(cmds) == 0 {
		return nil, nil
	}
	script := buildBatchScript(cmds, delimiter)
	budget := time.Duration(min(int64(timeout)*int64(len(cmds)), 60)) * time.Second

	session, err := c.client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = session.Close() }()

	// 输出缓冲须并发安全（syncBuf，RunSingle 同款）：超时路径 reaper 收口后
	// Run 的输出拷贝 goroutine 可能仍在写，主流程随后只做快照。
	var stdout, stderr syncBuf
	session.Stdout, session.Stderr = &stdout, &stderr
	// Python exec_command(combined, timeout=total_deadline) + read 的等价物：
	// Run 阻塞至远端 EOF，总墙钟由 budget 兜底。
	done := make(chan error, 1)
	go func() { done <- session.Run(script) }()
	var runErr error
	select {
	case runErr = <-done:
	case <-time.After(budget):
		// 通道级 Close 只发 CHANNEL_CLOSE、不解阻塞本地 Wait（本地解阻塞仅在
		// 对端关闭或连接级 dropAll，见 Conn 收口规约）：Run 残留至对端退出/
		// 连接收口后由后台 reaper 回收（RunSingle 超时路径同款）——同步等
		// <-done 会在半开连接上挂死击穿预算。
		go func() { _ = session.Close(); <-done }()
		runErr = errors.New("timed out")
	}
	if runErr != nil {
		// Python 不读 exit status：rc!=0 与"无 exit status 即断连"都不算错误，
		// 已收到的 stdout 照常切分；仅传输层故障（Write/新建流失败等）走错误外壳。
		var exitErr *sshExitError
		var missingErr *sshExitMissingError
		if !errors.As(runErr, &exitErr) && !errors.As(runErr, &missingErr) {
			return nil, fmt.Errorf("SSH batch to %s failed: %v", host, runErr)
		}
	}
	// 远端 stderr 静默丢弃（Python 仅 debug 日志；stderr 缓冲仅由桩内拷贝写）
	return splitBatchOut(utf8Replace(stdout.Bytes()), delimiter, host, len(cmds))
}
