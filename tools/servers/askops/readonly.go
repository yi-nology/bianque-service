// run_readonly_command 受审只读命令执行：面向领域专家（mw-ops/db-ops/cicd-ops/
// obs-ops 等）的
// 域 CLI 采集面——redis-cli 只读命令族、kafka-*.sh --describe、rabbitmqctl
// list_*、mysql -e 'SELECT/SHOW/…'、curl GET、docker/kubectl 只读子命令等。
//
// 安全模型（双层，任一层独立成立）：
//  1. 结构层：命令串按 shell 词法拆管道段（引号态感知，引号内 | 不分段），
//     硬拒命令替换/拼接/重定向/换行/控制字符/行接续反斜杠/子壳前缀——用户
//     面输入不可能组合出 shell 二次解释；
//  2. 语义层：每段 argv[0]（可带绝对路径/一层 sudo 前缀）必须在只读白名单，
//     危险二进制逐个参数受审（redis 只读命令表、SQL 首词表、curl 写旗标黑、
//     docker/kubectl/systemctl 子命令白、kafka 写操作旗标黑、journalctl
//     --vacuum 黑、tail -f/ping 无 -c/vmstat 无次数等流式挂起黑）。
//
// 失败可观测性（2026-10-02 深度优化轮）：执行脚本按管道段逐段拼 ` 2>&1`
// ——stderr 合并回传（mysql/sudo/redis-cli 的失败原因全走 stderr，丢弃=
// LLM 盲诊）；超时不再丢弃已收输出，部分结果随 timed_out 形态返回；流式/
// 跟随型旗标（tail -f、journalctl -f、kubectl logs -f、ping 无 -c、
// vmstat/iostat/sar 间隔无次数等）受审期拒绝——挂满预算零产出是误用。
//
// 可观测性：退出码经自有后缀 `; echo; echo __BQ_RC_$?` 回传（内核不查 rc），
// 解析成 exit_code（管道语义=末段退出码）；输出尾部截断（400 行 / 32KB），
// truncated 如实标注；执行缓冲另有 1MB 滚动上界（sshx 内核），丢过头部的批
// 显式报错。拒绝与业务错误一律裸 {"error": "..."}（包内约定）。
package askops

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// validateSegment 单管道段受审：argv[0] 白名单 + 逐二进制守卫。允许一层 sudo
// 前缀（含 sudo -u <user>/-g <group> 目标用户切换——sudo -u postgres psql 是
// PG 诊断的常规路径，只读语义不因切换用户改变，SSH 用户本就持有其 sudoers 面）、
// 前导 VAR=VALUE 环境赋值与绝对路径（basename 必须命中白名单）。
func validateSegment(seg string) string {
	if strings.HasPrefix(seg, "(") {
		return "subshell syntax rejected (injection guard)"
	}
	argv, err := splitArgv(seg)
	if err != nil {
		return err.Error()
	}
	if len(argv) == 0 {
		return "empty segment"
	}
	return validateArgv(argv)
}

// validateArgv 单条 argv 受审（validateSegment 的 argv 面；docker exec 内层命令
// 复用同一套白名单+逐二进制守卫，安全模型不因容器内层而放宽）。
func validateArgv(argv []string) string {
	if len(argv) == 0 {
		return "empty command"
	}
	if argv[0] == "sudo" {
		argv = argv[1:]
		// sudo 自身的身份切换旗标（-u root / --group=wheel）：剥掉再审目标命令
		for len(argv) > 0 {
			t := argv[0]
			if t == "-u" || t == "-g" || t == "--user" || t == "--group" {
				if len(argv) < 3 {
					return "sudo -u/-g without target command"
				}
				argv = argv[2:]
				continue
			}
			if strings.HasPrefix(t, "--user=") || strings.HasPrefix(t, "--group=") ||
				(len(t) > 2 && (strings.HasPrefix(t, "-u") || strings.HasPrefix(t, "-g"))) {
				argv = argv[1:]
				continue
			}
			break
		}
		if len(argv) == 0 {
			return "sudo without command"
		}
	}
	for len(argv) > 0 && envAssignRe.MatchString(argv[0]) {
		name := strings.ToUpper(argv[0][:strings.IndexByte(argv[0], '=')])
		// PATH/LD_* 劫持二进制与加载器解析：配合已落盘的同名/恶意 .so 可把
		// 白名单命令换成任意执行面（2026-10-02 安全批）
		if name == "PATH" || strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "DYLD_") {
			return fmt.Sprintf("environment assignment %q rejected (binary/loader resolution hijack)", argv[0])
		}
		argv = argv[1:]
	}
	if len(argv) == 0 {
		return "no command after env assignments"
	}
	if strings.Contains(argv[0], "..") || strings.HasPrefix(argv[0], "~") {
		return fmt.Sprintf("suspicious command path %q rejected", argv[0])
	}
	bin := path.Base(argv[0])
	if kafkaBinRe.MatchString(bin) {
		return kafkaGuard(bin, argv)
	}
	if guard, ok := guardedBins[bin]; ok {
		if r := guard(argv); r != "" {
			return bin + ": " + r
		}
		return ""
	}
	if plainReadCmds[bin] {
		return ""
	}
	return fmt.Sprintf("command %q is not in the read-only allowlist", bin)
}

// validateReadonly 命令串整体受审入口。
func validateReadonly(cmd string) error {
	if strings.TrimSpace(cmd) == "" {
		return fmt.Errorf("command is empty")
	}
	if r := structuralReject(cmd); r != "" {
		return fmt.Errorf("%s", r)
	}
	segs, err := splitPipeline(cmd)
	if err != nil {
		return err
	}
	for _, seg := range segs {
		if r := validateSegment(seg); r != "" {
			return fmt.Errorf("rejected: %s", r)
		}
	}
	return nil
}

// ---- 各二进制守卫 ----

var redisValueFlags = map[string]bool{
	"-h": true, "-p": true, "-a": true, "-n": true, "-u": true, "-s": true,
	"-r": true, "-i": true, // -r 重复次数 / -i 重复间隔（值不作命令词判读）
	"--host": true, "--port": true, "--pass": true, "--user": true, "--uri": true, "--socket": true,
	"--pattern": true, // --scan 的键匹配模式（值不作命令词判读）
}

// redis 只读命令表：裸读命令 + 嵌套读子命令。KEYS 不入表（O(N) 生产危害，
// SCAN/--bigkeys 覆盖）；FLUSH*/CONFIG SET/REPLICAOF/SHUTDOWN/EVAL 等写命令
// 天然被表外拒绝。
var redisBareReads = map[string]bool{
	"INFO": true, "PING": true, "DBSIZE": true, "TIME": true, "SCAN": true,
	"GET": true, "MGET": true, "TTL": true, "PTTL": true, "TYPE": true, "EXISTS": true,
	"STRLEN": true, "HGETALL": true, "HKEYS": true, "HVALS": true, "HLEN": true, "HMGET": true,
	"SMEMBERS": true, "SCARD": true, "SISMEMBER": true, "LRANGE": true, "LLEN": true, "LINDEX": true,
	"ZRANGE": true, "ZREVRANGE": true, "ZCARD": true, "ZSCORE": true, "ZCOUNT": true, "ZRANK": true,
	"RANDOMKEY": true, "ROLE": true, "LASTSAVE": true,
}
var redisNestedReads = map[string]map[string]bool{
	"CONFIG":   {"GET": true},
	"CLIENT":   {"LIST": true, "INFO": true, "GETNAME": true},
	"SLOWLOG":  {"GET": true, "LEN": true},
	"LATENCY":  {"HISTORY": true, "LATEST": true, "DOCTOR": true},
	"CLUSTER":  {"INFO": true, "NODES": true, "SLOTS": true, "MYID": true, "COUNT-KEYS-IN-SLOT": true},
	"SENTINEL": {"MASTERS": true, "MASTER": true, "SLAVES": true, "REPLICAS": true, "SENTINELS": true, "GET-MASTER-ADDR-BY-NAME": true},
	"MEMORY":   {"USAGE": true, "DOCTOR": true, "STATS": true},
	"OBJECT":   {"ENCODING": true, "FREQ": true, "IDLETIME": true, "REFCOUNT": true, "HELP": true},
	"COMMAND":  {"COUNT": true, "DOCS": true, "INFO": true, "GETKEYS": true},
	"ACL":      {"WHOAMI": true, "CAT": true},
	"XINFO":    {"GROUPS": true, "STREAMS": true, "CONSUMERS": true},
}

// buildReadonlyScript 受审命令的执行脚本形态：`{ cmd\n} 2>&1` 组级合并 stderr
// ——mysql 连不上/sudo 要密码/redis-cli 拒连等失败原因全走 stderr，丢弃=LLM
// 盲诊空猜。组重定向（而非逐段 2>&1）使 stderr 免疫下游 grep/tail 过滤
// （`redis-cli INFO | grep memory` 连不上时错误文本不再被 grep 滤掉）。重定向
// 由工具在受审之后拼接，不构成注入面；`}` 前置换行保证组闭合词恒在命令位
// （段内未引号 `}` 只可能是参数——出现在 `|` 后命令位的形态已被分段白名单
// 拒绝）。exit_code 语义 = 管道末段退出码（POSIX sh 无 pipefail，首段失败经
// 合并后的 stderr 文本可见）。cmd 已过 validateReadonly（无换行/行接续）。
// RC 必须先存 `__bqrc=$?` 再打空行——空行 echo 自身会重置 $?（实弹 2026-10-10
// Docker 被测体：mount 权限失败报 __BQ_RC_0，受审执行 10 步 4 败全部假成功、
// post-verify 10/10 假阳性；单测桩自造 marker 串照不见此 shell 语义坑）。
func buildReadonlyScript(cmd string) string {
	return "{ " + cmd + "\n} 2>&1; __bqrc=$?; echo; echo " + rcMarker + "$__bqrc"
}

// readTimeoutParam timeout_seconds 入参解析单源（readonly 缺省 30/钳 5-60 与
// approved 缺省 120/钳 5-600 两口径共用）：schema 为 string，但 LLM 常传数字
// 形态（JSON number → float64 / int）——数字宽容收下、非数字串显式报错
// （静默回落缺省会让「要 60s」的调用悄悄变 30s）。缺省/空串 → def，钳制 5-hi。
func readTimeoutParam(req mcp.CallToolRequest, def, hi int) (int, error) {
	v, ok := req.GetArguments()["timeout_seconds"]
	if !ok || v == nil {
		return def, nil
	}
	clamp := func(n int) int { return min(max(n, 5), hi) }
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return def, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, fmt.Errorf("invalid timeout_seconds (integer 5-%d expected)", hi)
		}
		return clamp(n), nil
	case float64:
		return clamp(int(t)), nil
	case int:
		return clamp(t), nil
	default:
		return 0, fmt.Errorf("invalid timeout_seconds (integer 5-%d expected)", hi)
	}
}

// readTimeoutSeconds 只读面口径：缺省 30、钳制 5-60s。
func readTimeoutSeconds(req mcp.CallToolRequest) (int, error) {
	return readTimeoutParam(req, 30, 60)
}

// execSingleFn 执行槽位（可注入）：host 上一条命令，返回 stdout（超时路径为
// 已收部分输出，错误挂 ErrExecTimeout 哨兵——本地 BatchLocalStatus 无错误概念，
// 合成同串保持两路同形态）。timeout 上限 60s 由 Batch/BatchLocal 的总预算钳制。
var execSingleFn = func(host, script string, timeoutSec int) (string, error) {
	return execSingleCore(host, script, timeoutSec, 0)
}

// execSingleCore 单命令执行内核（readonly 缺省预算 / approved 放开上界共用）：
// totalSec<=0 取 60s 缺省——BatchLocalStatusBudget 与 BatchLocalStatus、
// BatchBudgetCap 与 Batch 在该取值下语义等价（sshx 单源）。超时路径为已收
// 部分输出，错误挂 ErrExecTimeout 哨兵。
func execSingleCore(host, script string, timeoutSec, totalSec int) (string, error) {
	if isLocalFn(host) {
		outs, timedOut := sshx.BatchLocalStatusBudget(host, []string{script}, timeoutSec, totalSec)
		if len(timedOut) > 0 && timedOut[0] {
			// 用哨兵而非 errors.New("timed out")：后者是**另一个值**，调用方
			// errors.Is(ErrExecTimeout) 判不出来（2026-10-18 收口）。
			return outs[0], sshx.ErrExecTimeout
		}
		if len(outs) > 0 {
			return outs[0], nil
		}
		return "", nil
	}
	delim, derr := sshx.RandomDelimiter()
	if derr != nil {
		return "", derr
	}
	conn, err := dialFn(host, timeoutSec)
	if err != nil {
		return "", fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = conn.Close() }()
	outs, err := conn.BatchBudgetCap(host, []string{script}, timeoutSec, totalSec, delim, sshx.DefaultStreamCap)
	if err != nil {
		if len(outs) > 0 {
			return outs[0], err // 超时部分输出随错误带回
		}
		return "", err
	}
	if len(outs) == 0 {
		return "", nil
	}
	return outs[0], nil
}

// runReadonlyPayload run_readonly_command 的成功形态。
type runReadonlyPayload struct {
	Command   string `json:"command"`
	Output    string `json:"output"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Truncated bool   `json:"truncated"`
	TimedOut  bool   `json:"timed_out,omitempty"`
}

// readonlyHandler run_readonly_command：受审 → 拼合并脚本（逐段 2>&1 + 标记
// 后缀）→ 执行 → 解析退出码与尾部截断。超时（errors.Is ErrExecTimeout）回
// timed_out 形态，已收部分输出照常解析回传；其余错误走裸 {"error": ...}
// （包内约定）。
func readonlyHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		cmd := req.GetString("command", "")
		if verr := validateReadonly(cmd); verr != nil {
			return serverkit.StructuredRawResult(result.BareError(verr.Error())), nil
		}
		// 与固定十工具不同，这里不做 check_host 预检：本工具的执行本身就是一次
		// 拨号，失败时错误串等价（SSH batch to %s failed: ...）；预检只会把每次
		// 调用的握手次数翻倍（一次诊断多轮调用，成本可观）。固定工具保留预检
		// 是既有行为契约，runner 无此包袱。
		timeout, terr := readTimeoutSeconds(req)
		if terr != nil {
			return serverkit.StructuredRawResult(result.BareError(terr.Error())), nil
		}
		out, xerr := execSingleFn(host, buildReadonlyScript(strings.TrimSpace(cmd)), timeout)
		if xerr != nil {
			if errors.Is(xerr, sshx.ErrExecTimeout) {
				_, partial := parseRCMarker(out)
				capped, _ := tailCap(partial)
				return serverkit.Structured(runReadonlyPayload{
					Command: strings.TrimSpace(cmd), Output: capped, TimedOut: true,
				}), nil
			}
			return serverkit.StructuredRawResult(result.BareError(xerr.Error())), nil
		}
		exitCode, out := parseRCMarker(out)
		out, truncated := tailCap(out)
		return serverkit.Structured(runReadonlyPayload{
			Command: strings.TrimSpace(cmd), Output: out, ExitCode: exitCode, Truncated: truncated,
		}), nil
	}
}

// parseRCMarker 剥最后一行 __BQ_RC_N 标记，返回退出码（缺失为 nil）与余下输出。
func parseRCMarker(out string) (*int, string) {
	locs := rcLineRe.FindAllStringIndex(out, -1)
	if len(locs) == 0 {
		return nil, out
	}
	loc := locs[len(locs)-1]
	n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(out[loc[0]:loc[1]]), rcMarker))
	if err != nil {
		return nil, out
	}
	return &n, strings.TrimRight(out[:loc[0]]+out[loc[1]:], "\n")
}

// tailCap 尾部截断：先按行（≤400 行内容，trailing \n 的行终止形态保留），
// 再按字节（≤32KB，字节截断后从下一行首对齐——半行丢弃）。
func tailCap(out string) (string, bool) {
	if len(out) <= maxOutBytes && strings.Count(out, "\n") <= maxOutLines {
		return out, false
	}
	lines := strings.Split(out, "\n")
	if len(lines) > maxOutLines {
		if lines[len(lines)-1] == "" && len(lines) > maxOutLines+1 {
			lines = append(lines[len(lines)-maxOutLines-1:len(lines)-1], "")
		} else {
			lines = lines[len(lines)-maxOutLines:]
		}
	}
	s := strings.Join(lines, "\n")
	if len(s) > maxOutBytes {
		s = s[len(s)-maxOutBytes:]
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
	}
	return s, true
}

// ---- run_readonly_commands：批量形态 ----

// maxBatchCommands 单批命令上限：多命令面板一次会话收口（一条 SSH 连接、一批
// 定界符切分），超上限拒绝——批越大总预算被 min(timeout×N, 60s) 摊得越薄。
const maxBatchCommands = 10

// execMultiFn 批量执行槽位（可注入）：与 execSingleFn 同构，一次连接跑整批，
// 返回逐命令 stdout（超时路径为已收部分）。总预算 min(timeout×N, 60s) 由
// Batch/BatchLocal 内核钳制；整批超时（远程）或任一条超时（本地）以
// ErrExecTimeout 哨兵返回，部分结果随返回值带回。定界符每批随机
// （sshx.RandomDelimiter）——echo/grep 命中固定常量即打爆整批的碰撞面归零。
var execMultiFn = func(host string, scripts []string, timeoutSec int) ([]string, error) {
	return execMultiCore(host, scripts, timeoutSec, 0)
}

// execMultiCore 批量执行内核（execSingleCore 的整批形态，一次连接跑完整批）。
func execMultiCore(host string, scripts []string, timeoutSec, totalSec int) ([]string, error) {
	if isLocalFn(host) {
		outs, timedOut := sshx.BatchLocalStatusBudget(host, scripts, timeoutSec, totalSec)
		for _, to := range timedOut {
			if to {
				return outs, sshx.ErrExecTimeout // 哨兵而非新错误（见 execSingleCore 同款说明）
			}
		}
		return outs, nil
	}
	delim, derr := sshx.RandomDelimiter()
	if derr != nil {
		return nil, derr
	}
	conn, err := dialFn(host, timeoutSec)
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = conn.Close() }()
	return conn.BatchBudgetCap(host, scripts, timeoutSec, totalSec, delim, sshx.DefaultStreamCap)
}

// runReadonlyBatchPayload 批量形态：results 与入参命令一一对应。
type runReadonlyBatchPayload struct {
	Results []runReadonlyPayload `json:"results"`
}

// readonlyBatchHandler run_readonly_commands：全量受审（任一被拒整批拒绝并给
// 出序号）→ 逐条拼合并脚本（逐段 2>&1 + 标记后缀）→ 单连接整批执行 → 逐条
// 解析退出码与截断。整批超时（错误串含 "timed out"）不再整体报错：已收部分
// 输出照常切分，无标记（未完成）的条目逐条标 timed_out——完成的命令结果照常
// 可用。
func readonlyBatchHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		cmds, err := req.RequireStringSlice("commands")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if len(cmds) == 0 || len(cmds) > maxBatchCommands {
			return serverkit.StructuredRawResult(result.BareError(fmt.Sprintf(
				"commands must contain 1-%d entries, got %d", maxBatchCommands, len(cmds)))), nil
		}
		for i, c := range cmds {
			if verr := validateReadonly(c); verr != nil {
				return serverkit.StructuredRawResult(result.BareError(fmt.Sprintf("commands[%d] %v", i, verr))), nil
			}
		}
		timeout, terr := readTimeoutSeconds(req)
		if terr != nil {
			return serverkit.StructuredRawResult(result.BareError(terr.Error())), nil
		}
		scripts := make([]string, len(cmds))
		for i, c := range cmds {
			scripts[i] = buildReadonlyScript(strings.TrimSpace(c))
		}
		outs, xerr := execMultiFn(host, scripts, timeout)
		timedOutBatch := xerr != nil && errors.Is(xerr, sshx.ErrExecTimeout)
		if xerr != nil && !timedOutBatch {
			return serverkit.StructuredRawResult(result.BareError(xerr.Error())), nil
		}
		results := make([]runReadonlyPayload, 0, len(cmds))
		for i, c := range cmds {
			out := ""
			if i < len(outs) {
				out = outs[i]
			}
			exitCode, out := parseRCMarker(out)
			out, truncated := tailCap(out)
			results = append(results, runReadonlyPayload{
				Command: strings.TrimSpace(c), Output: out, ExitCode: exitCode,
				Truncated: truncated,
				// 完成的命令必有标记：无标记即未完成（超时/预算耗尽未执行）
				TimedOut: timedOutBatch && exitCode == nil,
			})
		}
		return serverkit.Structured(runReadonlyBatchPayload{Results: results}), nil
	}
}
