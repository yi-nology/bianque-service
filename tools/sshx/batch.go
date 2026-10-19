// 远程批量执行：单 exec channel 上串行跑整批命令（组装 `"{cmd}\necho {delim}"`
// 以 \n join 的脚本），按定界符切分 stdout 还原逐命令输出。host 是否走本地由
// 调用方 IsLocal 判定（与 BatchLocal 的分工）。
//
// 行为契约（消费方依赖，不随实现变）：
//   - 远端 stderr 静默丢弃、rc!=0 不算错误（不查 exit status，命令自身用
//     `command -v` 等守卫兜底）；
//   - 定界符碰撞错误串不带 "SSH batch to %s failed" 外壳；
//   - stdout utf-8 replace 解码（非法字节 → U+FFFD）；
//   - 整批总墙钟 budget = min(timeout*len, 60)s——严格总预算，防慢速滴流
//     无限续命冻结会话；
//   - 超时（ErrBatchTimeout）：已收 stdout 照常切分随错误返回（部分结果可
//     用）；stdout 缓冲滚动丢过头部（1MB 上界）→ 显式报错（段归属不可靠）。
//
// 既知形态：Conn 由 Dial 持有、调用方负责 Close（接口契约拆分 Dial/Batch）。
package sshx

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// BatchDelim ask-ops 固定批处理定界符（scriptx 后续传随机值，参数化入口见
// (*Conn).Batch 的 delimiter 形参）。
const BatchDelim = "__AIOPS_BATCH_DELIM__"

// ErrBatchTimeout 整批总预算耗尽哨兵：超时路径不再丢弃已收 stdout——快照照常
// 定界切分（不足段补 ""）随错误一起返回，供调用方回传部分结果。
//
// ⚠️ 它是 ErrExecTimeout 的**别名**，不是第二个哨兵（2026-10-18 收口）。此前两者
// 是两个不同的 errors.New("timed out")：值不同、文本相同，于是所有消费方都无法用
// errors.Is 判定，只能退回 strings.Contains(err.Error(), "timed out")——本仓五处
// （askops readonly×2 / approved×2 + bianque approved_exec×1）的文本判定全部由此而来。
// 单命令与批量超时本来就是同一类事实，给两个名字会让每个消费方都要写两次匹配。
// 名字保留是为了让 batch.go 的判读点自解释；判定用 errors.Is(ErrExecTimeout)。
var ErrBatchTimeout = ErrExecTimeout

// batchScriptFor 选批处理脚本文本形态。
//
// envOK=true → 环境变量形态（真实定界符不在脚本文本、不在 argv；
// `ps -eo cmd` 只打印 argv，**不打印环境变量** → 自观测不再自撞）。
// envOK=false → 脚本文本形态（Setenv 被服务端拒绝时的降级路径）。
//
// 单独抽出来是为了**可测**：形态选择是这条修复的决策点，
// 若决策点埋在 BatchBudgetCap 的分支里，测试只能测到辅助函数，
// 变异「把 true 改成 false」照样全绿——那样的用例钉不住任何东西。
func batchScriptFor(cmds []string, delimiter string, envOK bool) string {
	if envOK {
		return buildBatchScriptWith(cmds, delimiter, true)
	}
	return buildBatchScript(cmds, delimiter)
}

// buildBatchScript 组装远端批处理脚本：每条命令后追加 echo DELIM，以 \n join。
//
// # 定界符为什么**不在脚本文本里**（2026-10-20 实弹修复）
//
// 旧写法把真实定界符直接写进脚本正文。后果是**自观测碰撞**：
//
// 脚本经 `session.Run(script)` 作为 SSH exec 的命令文本执行 → 它的 argv
// 里含定界符 → 而采集面恰好有 `ps -eo ... cmd` 这条命令（top_cpu_procs /
// top_mem_procs）→ ps 把**批处理脚本自身的命令行**打印进 stdout →
// 该 stdout 含定界符 → 定界符切分判定「段数 > n+1」→ **整批结果丢弃**。
//
// 失效形态极隐蔽：不是采集不到，而是**采集到别的**——同一批里其他命令的
// 正常结果被一起丢掉，只留一个「SSH batch delimiter collision」错误。
// 实测（Docker 容器诊断，2026-10-20）：3 次跑 3 次中。
//
// 修法：定界符走**环境变量**，脚本正文只引用变量名。
// `ps -eo cmd` 只打印 argv，**不打印环境变量** → 自观测看不到定界符 →
// 不再自撞。真实定界符也就不再出现在任何 argv 里。
//
// 兼容：`Setenv` 可能被服务端拒绝（sshd 未配 AcceptEnv），
// 此时降级回「定界符写进脚本文本」的旧路径（概率低的随机定界符兜底）。
func buildBatchScript(cmds []string, delimiter string) string {
	return buildBatchScriptWith(cmds, delimiter, false)
}

// delimEnvName 定界符的环境变量名。
const delimEnvName = "AIOPS_BATCH_DELIM"

// buildBatchScriptWith 组装远端批处理脚本。
//
// envMode=true 时脚本正文用 `echo "$AIOPS_BATCH_DELIM"` 引用环境变量，
// 真实定界符由 Setenv 注入（不进脚本文本、不进 argv）。
func buildBatchScriptWith(cmds []string, delimiter string, envMode bool) string {
	marker := delimiter
	if envMode {
		marker = `"$` + delimEnvName + `"`
	}
	parts := make([]string, 0, len(cmds))
	for _, c := range cmds {
		parts = append(parts, c+"\necho "+marker)
	}
	return strings.Join(parts, "\n")
}

// splitBatchOut 按定界符切分原始 stdout 并还原逐命令结果：
// 段数 > n+1 → 碰撞错误；段数 < n →
// 补 ""；每段 strings.TrimLeft 换行，截取前 n 段。
func splitBatchOut(raw, delimiter, host string, n int) ([]string, error) {
	parts := strings.Split(raw, delimiter)
	if len(parts) > n+1 {
		// ⚠️ 错误串是**对外契约**（既有用例逐字节钉死，消费方可能匹配它）：
		// 不得在这里追加任何字段。定界符形态（env / script-text）的可观察性
		// 改由降级路径的日志承担，见 BatchBudgetCap 里的 envOK 说明。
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

// utf8Replace 非法 UTF-8 字节序列替换为 U+FFFD（按每段连续非法字节 run 替换
// 一个——连续多字节非法序列的替换个数少于逐字节口径）；运维输出均为文本，
// 定界符切分不受影响。
func utf8Replace(b []byte) string {
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

// RandomDelimiter 每批随机定界符：`__AIOPS_BATCH_DELIM__` + hex(16 随机字节)
// （crypto/rand，scriptx 既有口径收编为单源——固定常量定界符可被命令输出撞车，
// 随机化后碰撞概率归零）。熵源故障返回错误。
func RandomDelimiter() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random delimiter: %v", err)
	}
	return BatchDelim + hex.EncodeToString(b[:]), nil
}

// Batch 在一条 SSH 连接上批量执行 cmds，返回与 cmds 等长的 stdout 切片（顺序
// 一致）。host 仅用于错误串（原始入参形态）；delimiter 参数化（各消费方一律
// 经 RandomDelimiter 每批随机，固定常量仅供前缀识别）；timeout 为单命令预算，总预算
// min(timeout*len(cmds), 60) 秒。远端 rc!=0 与远端 stderr 均不算错误；空 cmds
// 返回 nil。捕获缓冲上界 DefaultStreamCap；大产出契约面用 BatchCap 放大。
//
// 错误串钉点：会话/执行失败 → "SSH batch to %s failed: %v"；定界符碰撞 →
// "SSH batch delimiter collision: ..."（无外壳，见 splitBatchOut）。
func (c *Conn) Batch(host string, cmds []string, timeout int, delimiter string) ([]string, error) {
	return c.BatchCap(host, cmds, timeout, delimiter, DefaultStreamCap)
}

// BatchCap Batch 的捕获缓冲上界形参变体：capBytes 为整批 stdout 共享的滚动
// 尾窗上界（≤0 取 DefaultStreamCap）——scriptx read_files（单文件 10MB 契约）
// 按 readFileCap×N+slack 放大，其余调用面保持 1MB 缺省。整批总预算与 Batch
// 一致：min(timeout*len(cmds), 60) 秒。
func (c *Conn) BatchCap(host string, cmds []string, timeout int, delimiter string, capBytes int64) ([]string, error) {
	return c.BatchBudgetCap(host, cmds, timeout, 0, delimiter, capBytes)
}

// BatchBudgetCap Batch 的总预算形参变体：maxTotalSec 为整批总墙钟上界
// （≤0 取 60，与 Batch/BatchCap 缺省一致）。变更类执行（ask-ops
// run_approved_command：装包/重载服务等）单命令预算可到数百秒，60s 硬顶
// 不够用——预算上界由此形参放开（调用方仍应给出有界值）。
func (c *Conn) BatchBudgetCap(host string, cmds []string, timeout, maxTotalSec int, delimiter string, capBytes int64) ([]string, error) {
	if len(cmds) == 0 {
		return nil, nil
	}
	if maxTotalSec <= 0 {
		maxTotalSec = 60
	}
	script := buildBatchScript(cmds, delimiter)
	budget := time.Duration(min(int64(timeout)*int64(len(cmds)), int64(maxTotalSec))) * time.Second

	session, err := c.client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = session.Close() }()

	// 定界符走环境变量（2026-10-20 修复自观测碰撞）：
	// 真实定界符不落在脚本文本、不落在 argv → `ps -eo cmd` 看不到它 →
	// 采集面自观测（top_cpu_procs / top_mem_procs）不再把批处理脚本自身的
	// 命令行打进 stdout → 不再自撞 → 不再「整批结果丢弃」。
	//
	// Setenv 可能被服务端拒绝（sshd 未配 AcceptEnv）→ 降级回脚本文本形态
	// （此时用随机定界符兜底，碰撞概率极低）。降级不是失败：
	// 批处理能力不该因为「服务端不接受 env」而整个不可用。
	//
	// 降级是**可观察**的：走 warnf 一行日志说明「定界符改走脚本文本形态」。
	// 排查时需要知道这一点——否则遇到碰撞会误以为是随机巧合。
	// （碰撞错误串本身是逐字节钉死的对外契约，不得改；形态信息走日志走。）
	envOK := session.Setenv(delimEnvName, delimiter) == nil
	if !envOK {
		warnf("sshx: 批量执行降级：环境变量注入被拒，定界符改走脚本文本形态（host=%s）", host)
	}
	script = batchScriptFor(cmds, delimiter, envOK)

	// 输出缓冲须并发安全（syncBuf，RunSingle 同款）：超时路径 reaper 收口后
	// Run 的输出拷贝 goroutine 可能仍在写，主流程随后只做快照。
	stdout, stderr := newSyncBuf(capBytes), newSyncBuf(capBytes)
	session.Stdout, session.Stderr = stdout, stderr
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
		runErr = ErrBatchTimeout
	}
	// stdout 快照一次：超时路径与正常路径共用（超时不再丢弃已收输出）。
	stdoutSnap := utf8Replace(stdout.Bytes())
	if runErr != nil {
		// 超时：部分输出照常切分随哨兵错误返回；仅传输层故障（Write/新建流
		// 失败等）走错误外壳。不读 exit status：rc!=0 与"无 exit status 即断
		// 连"都不算错误，已收到的 stdout 照常切分。
		if errors.Is(runErr, ErrBatchTimeout) {
			outs, serr := splitBatchOut(stdoutSnap, delimiter, host, len(cmds))
			if serr != nil {
				return nil, fmt.Errorf("SSH batch to %s failed: %v", host, runErr)
			}
			return outs, fmt.Errorf("SSH batch to %s failed: %w (partial output returned)", host, runErr)
		}
		var exitErr *sshExitError
		var missingErr *sshExitMissingError
		if !errors.As(runErr, &exitErr) && !errors.As(runErr, &missingErr) {
			return nil, fmt.Errorf("SSH batch to %s failed: %v", host, runErr)
		}
	}
	// 缓冲滚动丢过头部：定界符边界已不完整，逐段归属不可靠——显式报错而非
	// 静默错位（提示调用方用 head/tail 裁量输出）。
	if d := stdout.Dropped(); d > 0 {
		return nil, fmt.Errorf(
			"SSH batch output exceeded the %dMB capture buffer (%d leading bytes dropped); "+
				"per-command attribution is unreliable — bound each command with head/tail (host=%s)",
			DefaultStreamCap>>20, d, host)
	}
	// 远端 stderr 静默丢弃
	return splitBatchOut(stdoutSnap, delimiter, host, len(cmds))
}
