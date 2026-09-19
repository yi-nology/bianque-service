// 单命令 argv 执行：security-assistant _run_remote 的 SSH 执行内核（server.py
// :493-504）——argv 逐个 ShellQuote 后空格连接（shlex.quote 语义），在一条已建连
// 的 Conn 上开 exec session，全量读 stdout/stderr 后取 exit status。
//
// 有意不复用 RunSingle：那是 terminal-assistant 的 sudo 密码嗅探语义（5s 嗅探
// 窗口 + 提示正则），security 远程执行无此概念。与 RunSingle 的语义差异：
//   - 不嗅探 sudo：总等待预算即 timeout；
//   - 无 exit status → rc=-1 且不算错误（paramiko recv_exit_status 对端未发
//     status 返回 -1 的语义，与 RunSingle 同构）；
//   - 超时 → ErrExecTimeout（"timed out"）；会话/传输层故障 → 原始错误
//     原样上抛，由唯一消费方 securityx 层加 Python 可观察的
//     "remote execution error: %v" 前缀承接（写入 stderr 并 invalidate
//     连接，server.py:505-510），本层不叠加错误外壳。
//
// Python 语义要点（均有意保留）：
//   - stdin 关闭：Go Session.Run 在 Stdin 为 nil 时不挂载标准输入（对端立即
//     EOF），等价 Python exec_command 后的 stdin.close()；
//   - 输出 utf-8 replace 解码（非法字节 → U+FFFD，见 utf8Replace）；
//   - 不做换行归一：Python 读侧是 bytes.decode().strip()（无 text=True 的
//     universal newlines），内嵌 \r\n 原样保留，仅 strip 首尾（securityx 层做）。
//
// 真相源：security-assistant/server.py:493-504（exec/读/rc）、:505-510（异常
// → stderr + invalidate，属 securityx RunRemote）。
package sshx

import (
	"errors"
	"strings"
	"time"
)

// aliveWatchdog 探活看门狗：SendRequest(wantReply=true) 在半开连接（NAT/
// conntrack 静默丢弃——池化空闲连接的正常命运）上会无限阻塞，而 Python
// transport.is_active() 是内存标志零网络永不阻塞——Go 侧以看门狗兜底：
// 超窗即 Close 连接（解除请求阻塞）并判失活，调用方（池）丢弃重建。
var aliveWatchdog = 3 * time.Second

// Alive 连接健康探测：向对端发 keepalive@openssh.com 全局请求（want reply）
// 并等回复，出错即视作失效。Python 侧 pool.get 命中缓存时以
// transport.is_active() 判活（server.py:365-369）；Go x/crypto 无等价 flag，
// keepalive Request 是惯用探活手段（OpenSSH 同款心跳），任务钉点指定。
// SendRequest 经 aliveWatchdog 看门狗兜底：半开连接（不断开也不回包）时
// Close 连接强制解除阻塞并返回 false——探活不得无界阻塞（否则持池锁拖死
// 全部 host 的 Get/Invalidate，且 exec 的超时预算此时尚未启动）。
func (c *Conn) Alive() bool {
	type result struct{ ok bool }
	done := make(chan result, 1)
	go func() {
		_, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil)
		done <- result{err == nil}
	}()
	select {
	case r := <-done:
		return r.ok
	case <-time.After(aliveWatchdog):
		// 半开连接：关闭即解除 SendRequest 阻塞（缓冲通道保证 goroutine 发送
		// 不悬挂，RunSingle 超时路径同款回收模式），返回 false 交调用方重建。
		_ = c.Close()
		<-done
		return false
	}
}

// RunArgv 在 Conn 上执行 argv：逐个 ShellQuote 空格连接（Python
// " ".join(shlex.quote(arg) for arg in command) 逐字等价）后 exec，返回
// (stdout, stderr, rc, err)：
//   - rc：exit status；对端关闭未发 status → -1（不算错误）；
//   - 超时（timeout 秒总墙钟预算）→ ErrExecTimeout 且 rc=-1（Python
//     exec_command(timeout=...) 的读超时逃逸成异常，由 securityx 归一；
//     Go 侧总墙钟比逐读空闲超时更严格，防冻结目标一致，见 batch.go 同款取舍）；
//   - 会话/传输层故障 → 原始错误原样上抛（错误串形态由唯一消费方 securityx
//     统一加 Python 可观察的 "remote execution error: %v" 外壳——server.py:506，
//     本层不叠加第二层外壳）且 rc=-1。
//
// rc!=0 不是错误。输出 utf-8 replace，不做换行归一。
// host 形参仅保留契约形态（错误外壳已上移 securityx 层，本层错误串不含 host）。
func (c *Conn) RunArgv(host string, argv []string, timeout int) (stdout, stderr string, rc int, err error) {
	quoted := make([]string, 0, len(argv))
	for _, a := range argv {
		quoted = append(quoted, ShellQuote(a))
	}
	command := strings.Join(quoted, " ")

	session, err := c.client.NewSession()
	if err != nil {
		return "", "", -1, err // 会话故障：原始错误交外层统一外壳（securityx 层）
	}
	defer func() { _ = session.Close() }()

	// 输出缓冲须并发安全（syncBuf，RunSingle 同款）：超时路径 reaper 收口后
	// Run 的输出拷贝 goroutine 可能仍在写，主流程随后只做快照。
	var out, errOut syncBuf
	session.Stdout, session.Stderr = &out, &errOut
	// Python exec_command + 全量 read 的等价物：Run 阻塞至远端 EOF，总墙钟由
	// timeout 兜底（batch.go 同款模式）。
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	var runErr error
	select {
	case runErr = <-done:
	case <-time.After(time.Duration(timeout) * time.Second):
		// 通道级 Close 不解阻塞本地 Wait（本地解阻塞仅在对端关闭或连接级
		// dropAll，见 Conn 收口规约）：后台 reaper 收口，同步等 <-done 会在
		// 半开连接上挂死——池化连接下调用方连 Invalidate 都轮不到。
		go func() { _ = session.Close(); <-done }()
		runErr = ErrExecTimeout
	}
	outStr, errOutStr := utf8Replace(out.Bytes()), utf8Replace(errOut.Bytes())
	switch {
	case errors.Is(runErr, ErrExecTimeout):
		return outStr, errOutStr, -1, runErr
	case runErr == nil:
		return outStr, errOutStr, 0, nil
	}
	// rc!=0 与"无 exit status 即断连"都不算错误（Python 不查 channel 状态，
	// 已收到的输出照常返回）；仅会话/传输层故障走错误外壳。
	var exitErr *sshExitError
	if errors.As(runErr, &exitErr) {
		return outStr, errOutStr, exitErr.ExitStatus(), nil
	}
	var missingErr *sshExitMissingError
	if errors.As(runErr, &missingErr) {
		return outStr, errOutStr, -1, nil // paramiko recv_exit_status 无 status → -1
	}
	return outStr, errOutStr, -1, runErr // 会话/传输层故障：原始错误交外层归一
}
