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
	"regexp"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ---- 词法：引号态感知的管道分段与 argv 切分 ----

// splitPipeline 按未加引号的 | 切管道段。引号态：单引号全字面；双引号内 \ 转义；
// 未闭合引号 / 空段报错。
func splitPipeline(cmd string) ([]string, error) {
	var segs []string
	var b strings.Builder
	var inSingle, inDouble bool
	flush := func() error {
		s := strings.TrimSpace(b.String())
		if s == "" {
			return fmt.Errorf("empty pipeline segment")
		}
		segs = append(segs, s)
		b.Reset()
		return nil
	}
	runes := []rune(cmd)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case inSingle:
			if r == '\'' {
				inSingle = false
			}
			b.WriteRune(r)
		case inDouble:
			if r == '\\' && i+1 < len(runes) {
				b.WriteRune(r)
				b.WriteRune(runes[i+1])
				i++
				continue
			}
			if r == '"' {
				inDouble = false
			}
			b.WriteRune(r)
		default:
			switch r {
			case '\'':
				inSingle = true
				b.WriteRune(r)
			case '"':
				inDouble = true
				b.WriteRune(r)
			case '|':
				if err := flush(); err != nil {
					return nil, err
				}
			default:
				b.WriteRune(r)
			}
		}
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("unterminated quote in command")
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return segs, nil
}

// splitArgv 单段切 argv：空白分隔，引号成组并剥引号（双引号内 \"→"、\\→\，
// 其余 \x 保留两字符；引号外 \ 转义下一字符）。引号闭合已由 splitPipeline 保证。
func splitArgv(seg string) ([]string, error) {
	var argv []string
	var b strings.Builder
	inSingle, inDouble := false, false
	flushTok := func() {
		if b.Len() > 0 {
			argv = append(argv, b.String())
			b.Reset()
		}
	}
	runes := []rune(seg)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case inSingle:
			if r == '\'' {
				inSingle = false
			} else {
				b.WriteRune(r)
			}
		case inDouble:
			if r == '\\' && i+1 < len(runes) {
				n := runes[i+1]
				if n == '"' || n == '\\' {
					b.WriteRune(n)
				} else {
					b.WriteRune(r)
					b.WriteRune(n)
				}
				i++
				continue
			}
			if r == '"' {
				inDouble = false
			} else {
				b.WriteRune(r)
			}
		default:
			switch {
			case r == '\'':
				inSingle = true
			case r == '"':
				inDouble = true
			case r == '\\':
				if i+1 >= len(runes) {
					return nil, fmt.Errorf("trailing backslash in command")
				}
				b.WriteRune(runes[i+1])
				i++
			case r == ' ' || r == '\t':
				flushTok()
			default:
				b.WriteRune(r)
			}
		}
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("unterminated quote in command")
	}
	flushTok()
	return argv, nil
}

// ---- 结构层守卫 ----

// structuralReject 引号感知的硬拒扫描：按 shell 语义分区域判读——
//   - 引号外：; & ` $( < > 换行/控制字符一律拒（组合/替换/重定向面）；
//   - 单引号内：全字面，放行（grep 'a|b&c'、SQL 括号等合法数据形态）；
//   - 双引号内：反引号与 $( 仍会展开 → 仍拒；; & < > 是字面量 → 放行
//     （curl "…?v&h=…" 这类 URL 形态解锁）。
//
// 错误串带命中点上下文片段，供调用方定位。
func structuralReject(cmd string) string {
	runes := []rune(cmd)
	quoteCtx := func(i int) string {
		lo := max(0, i-12)
		hi := min(len(runes), i+12)
		return strings.TrimSpace(string(runes[lo:hi]))
	}
	inSingle, inDouble := false, false
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if inSingle {
			if r == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if r == '\\' && i+1 < len(runes) {
				i++ // 双引号内转义：下一字符按字面
				continue
			}
			switch r {
			case '"':
				inDouble = false
			case '`':
				return fmt.Sprintf("forbidden backtick inside double quotes near %q (command substitution)", quoteCtx(i))
			case '$':
				if i+1 < len(runes) && runes[i+1] == '(' {
					return fmt.Sprintf("forbidden $( inside double quotes near %q (command substitution)", quoteCtx(i))
				}
			}
			continue
		}
		if r < 0x20 || r == 0x7f {
			return "control character in command (injection guard)"
		}
		switch r {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case ';', '&', '<', '>', '`':
			return fmt.Sprintf("forbidden %q near %q (injection guard: only plain pipelines accepted; quote it if it is literal data)", string(r), quoteCtx(i))
		case '$':
			if i+1 < len(runes) && runes[i+1] == '(' {
				return fmt.Sprintf("forbidden $( near %q (command substitution)", quoteCtx(i))
			}
		}
	}
	if strings.HasSuffix(strings.TrimSpace(cmd), "\\") {
		return "trailing backslash (line continuation) rejected"
	}
	return ""
}

// ---- 语义层：白名单与逐二进制守卫 ----

// plainReadCmds 无参守卫的只读命令集（basename 匹配）。不入表的有明确理由：
// awk(system())、sed(-i)、find(-exec/-delete)、xargs(执行任意命令)、nc/telnet
// （建连）、tcpdump（抓包面）、env/printenv（泄密面）、一切解释器与写类工具；
// tail/dmesg/lsof/ping/vmstat/iostat/sar（流式/采样挂起）与 sort(-o 落盘)/
// date(-s 改时钟)/hostname(<名> 改主机名)/timedatectl(set-*)/ethtool(网卡写
// 旗标) 十二件在 guardedBins 逐参数受审——无参放行会让 sudo 前缀下的写形态
// （sort -o 落盘、date -s 改时钟等）直穿只读审计。
var plainReadCmds = map[string]bool{
	// 观测与文本处理（head/cat 无跟随与落盘形态，直接放行）
	"cat": true, "head": true, "grep": true, "egrep": true, "fgrep": true,
	"uniq": true, "wc": true, "cut": true, "tr": true, "jq": true,
	"echo": true, "stat": true, "file": true, "md5sum": true, "sha256sum": true,
	"basename": true, "dirname": true,
	// 主机资源与进程
	"ps": true, "free": true, "uptime": true, "df": true, "du": true, "ls": true,
	"lsmod": true, "ss": true, "netstat": true,
	// 网络诊断
	"dig": true, "nslookup": true, "host": true,
	"findmnt": true,
	// 存储/平台只读
	"lsblk": true, "blkid": true, "vgdisplay": true, "lvdisplay": true, "pvdisplay": true,
	"sestatus": true, "getenforce": true, "nkvers": true,
	// 系统事实
	"uname": true, "id": true, "whoami": true, "w": true,
}

// firstPositional 找首个非旗标 token（跳过值接旗标与其值）。返回 token 与下标。
func firstPositional(argv []string, valueFlags map[string]bool) (string, int) {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if strings.HasPrefix(t, "-") && t != "-" {
			if valueFlags[t] {
				i++
			}
			continue
		}
		return t, i
	}
	return "", -1
}

// sqlFirstWord SQL 语句首词（大写化，剥前导空白/括号与 -- 注释行）。
func sqlFirstWord(v string) string {
	s := strings.TrimSpace(v)
	s = strings.TrimLeft(s, "( \t")
	if strings.HasPrefix(s, "--") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = strings.TrimLeft(strings.TrimSpace(s[idx+1:]), "( \t")
		}
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return strings.ToUpper(strings.TrimRight(fields[0], ";("))
}

// sqlReadVerbs 只读 SQL 首词表（mysql/psql 共用；ANALYZE TABLE 更新统计、
// SET/CALL/源文件形态一律表外拒绝）。
var sqlReadVerbs = map[string]bool{
	"SELECT": true, "SHOW": true, "WITH": true, "EXPLAIN": true,
	"DESCRIBE": true, "DESC": true,
}

// extractFlagValue 取旗标值：形如 `-e VALUE` / `--execute VALUE`（flagValue 形）、
// `--execute=VALUE`（flagEq 形）或 `-eVALUE`（attached 形——单横旗标直接粘值，
// `mysql -e'SELECT 1'` 引号紧贴形态经 splitArgv 成组后即此形，2026-10-02 补）。
// 多见取首个，未见返回空。
func extractFlagValue(argv []string, flagValue, flagEq, attached []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		for _, f := range flagValue {
			if t == f && i+1 < len(argv) {
				return argv[i+1]
			}
		}
		for _, f := range flagEq {
			if strings.HasPrefix(t, f+"=") {
				return strings.TrimPrefix(t, f+"=")
			}
		}
		for _, f := range attached {
			if len(t) > len(f) && strings.HasPrefix(t, f) && !strings.HasPrefix(t, "--") {
				return t[len(f):]
			}
		}
	}
	return ""
}

// guardedBins 危险二进制的参数守卫：返回 "" 放行，非空为拒绝原因。
var guardedBins = map[string]func(argv []string) string{
	"redis-cli":            redisCliGuard,
	"mysql":                mysqlGuard,
	"mysqladmin":           mysqladminGuard,
	"psql":                 psqlGuard,
	"curl":                 curlGuard,
	"docker":               dockerGuard,
	"podman":               dockerGuard,
	"kubectl":              kubectlGuard,
	"argocd":               argocdGuard,
	"gitlab-runner":        gitlabRunnerGuard,
	"rabbitmqctl":          rabbitmqctlGuard,
	"rabbitmq-diagnostics": rabbitmqDiagnosticsGuard,
	"systemctl":            systemctlGuard,
	"journalctl":           journalctlGuard,
	"sysctl":               sysctlGuard,
	"openssl":              opensslGuard,
	"ip":                   ipGuard,
	// 流式/采样族：无参放行会让 LLM 高频形态（tail -f / ping x / vmstat 1）
	// 挂满预算——跟随与无界采样逐参数受审。
	"tail":   tailGuard,
	"dmesg":  dmesgGuard,
	"lsof":   lsofGuard,
	"ping":   pingGuard,
	"ping6":  pingGuard,
	"vmstat": samplingGuard,
	"iostat": samplingGuard,
	"sar":    samplingGuard,
	// 写形态族：无参只读、带写旗标即变写工具——sudo 前缀下就是 root 生效。
	"sort":        sortGuard,
	"date":        dateGuard,
	"hostname":    hostnameGuard,
	"timedatectl": timedatectlGuard,
	"ethtool":     ethtoolGuard,
}

var kafkaBinRe = regexp.MustCompile(`^kafka-(consumer-groups|topics|log-dirs|get-offsets|broker-api-versions|configs)\.sh$`)

// envAssignRe 形如 VAR=VALUE 的前导环境赋值（LC_ALL=C grep …）：跳过后审真实
// argv[0]；赋值进环境无执行面，语义仍是只读。
var envAssignRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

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

// redisCliGuard：首个非旗标 token 为 redis 命令词，查只读表；无命令词时仅放行
// 终止型采样旗标（--bigkeys/--hotkeys 的 SCAN 循环有界、--scan 键空间遍历有界，
// 2026-10-02 补 --scan——纯只读遍历此前被误拒）。--latency/--stat 族连续采样
// 不终止，不入表。
func redisCliGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		switch argv[i] {
		case "--bigkeys", "--hotkeys":
			continue
		case "--latency", "--latency-history", "--latency-dist", "--stat", "--monitor":
			return "continuous sampling mode rejected (use INFO / SLOWLOG / --bigkeys instead)"
		case "-r", "--repeat":
			if i+1 < len(argv) && strings.HasPrefix(argv[i+1], "-") {
				return "-r with a negative count repeats forever (rejected)"
			}
		}
	}
	cmd, idx := firstPositional(argv, redisValueFlags)
	if cmd == "" {
		for i := 1; i < len(argv); i++ {
			if argv[i] == "--bigkeys" || argv[i] == "--hotkeys" || argv[i] == "--scan" {
				return ""
			}
		}
		return "no redis command given"
	}
	cmd = strings.ToUpper(cmd)
	if redisBareReads[cmd] {
		return ""
	}
	if subs, ok := redisNestedReads[cmd]; ok {
		if idx+1 < len(argv) && subs[strings.ToUpper(argv[idx+1])] {
			return ""
		}
		return fmt.Sprintf("%s requires a read subcommand, got %q", cmd, argv[idx+1])
	}
	return fmt.Sprintf("redis command %q is not read-only", cmd)
}

// sqlNoInnerSemicolon 多语句防线：语句内部 ; 拒（尾随单个放行）。引号感知放行
// 后，'SELECT 1; DELETE …' 形态绕过首词检查的唯一通道就是这里。
func sqlNoInnerSemicolon(sql string) string {
	if s := strings.TrimRight(strings.TrimSpace(sql), ";"); strings.Contains(s, ";") {
		return "multi-statement SQL rejected (one read-only statement per call)"
	}
	return ""
}

// mysqlGuard：只接受显式只读语句（-e/--execute），拒绝 --init-command、文件形态
// 与多语句。
func mysqlGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if strings.HasPrefix(t, "--init") {
			return fmt.Sprintf("flag %q rejected (init command execution)", t)
		}
		if strings.HasPrefix(t, "--pager") {
			return fmt.Sprintf("flag %q rejected (--pager value is run via the shell = arbitrary command execution)", t)
		}
		if strings.HasPrefix(t, "--tee") {
			return fmt.Sprintf("flag %q rejected (--tee appends all output to a file)", t)
		}
		if t == "-p" || t == "--password" {
			return "bare -p/--password prompts for a password (batch stdin is empty → hangs until timeout); use client config (~/.my.cnf) or attached forms"
		}
	}
	sql := extractFlagValue(argv, []string{"-e", "--execute"}, []string{"--execute"}, []string{"-e"})
	if sql == "" {
		return "requires an explicit read-only statement via -e/--execute (first word: " + keyList(sqlReadVerbs) + ")"
	}
	if w := sqlFirstWord(sql); !sqlReadVerbs[w] {
		return fmt.Sprintf("statement must start with a read-only SQL verb (%s), got %q", keyList(sqlReadVerbs), w)
	}
	// 语句体写形态：INTO OUTFILE/DUMPFILE 服务端落盘、FOR UPDATE 锁读等
	if r := sqlWriteScan(sql); r != "" {
		return r
	}
	return sqlNoInnerSemicolon(sql)
}

var mysqladminValueFlags = map[string]bool{
	"-h": true, "-P": true, "-u": true, "-p": true,
	"--host": true, "--port": true, "--user": true, "--password": true,
}

func mysqladminGuard(argv []string) string {
	subs := map[string]bool{"processlist": true, "status": true, "variables": true, "version": true, "ping": true, "extended-status": true}
	sub, _ := firstPositional(argv, mysqladminValueFlags)
	if sub == "" || !subs[strings.ToLower(sub)] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

// psqlGuard：只接受 -c/--command 显式只读语句；拒绝 -f 脚本文件与 \ 反斜杠
// 元命令（含 \! shell 逃逸）。
func psqlGuard(argv []string) string {
	verbs := cloneMap(sqlReadVerbs)
	verbs["TABLE"] = true
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-f" || argv[i] == "--file" {
			return "-f (script file) rejected"
		}
		if argv[i] == "-o" || strings.HasPrefix(argv[i], "--output") {
			return "-o/--output writes query output to a file (rejected)"
		}
		if argv[i] == "-W" || argv[i] == "--password" {
			return "bare -W/--password prompts for a password (batch stdin is empty → hangs until timeout); use .pgpass or PGPASSWORD via host env"
		}
	}
	sql := extractFlagValue(argv, []string{"-c", "--command"}, []string{"--command"}, []string{"-c"})
	if sql == "" {
		return "requires an explicit read-only statement via -c/--command (first word: " + keyList(verbs) + ")"
	}
	if strings.HasPrefix(strings.TrimSpace(sql), `\`) {
		return `meta-commands (leading backslash, incl. \! shell escape) rejected`
	}
	if w := sqlFirstWord(sql); !verbs[w] {
		return fmt.Sprintf("statement must start with a read-only SQL verb (%s), got %q", keyList(verbs), w)
	}
	// 语句体写形态：INTO TABLE 建表、FOR UPDATE 锁读、EXPLAIN ANALYZE 执行
	// DML、数据修改 CTE（sqlWriteScan 与 mysql 共用）
	if r := sqlWriteScan(sql); r != "" {
		return r
	}
	return sqlNoInnerSemicolon(sql)
}

// curl 写形态旗标：方法改写/数据体/落盘/配置文件/cookie 写入。
var curlExactWriteFlags = map[string]bool{
	"-T": true, "-X": true, "-o": true, "-O": true, "-K": true, "-c": true,
	"-d": true, "-F": true, "-D": true,
	"--request": true, "--output": true, "--remote-name": true, "--config": true,
	"--cookie-jar": true, "--netrc-file": true, "--upload-file": true,
	"--json": true, // curl ≥7.82：等价 -d 的 POST 形态（不在 --data 前缀族内）
	"--dump-header": true,  // 落盘
	"--stderr":      true,  // stderr 重定向落盘
	"--trace":       true,  // 调试流落盘（--trace-time 是修饰符，exact 匹配不误伤）
	"--trace-ascii": true,  // 调试流落盘
}

var curlWriteFlagPrefixes = []string{"--data", "--form", "--post", "--upload"}

func curlGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if curlExactWriteFlags[t] {
			return fmt.Sprintf("write-side flag %q rejected (GET-style probes only)", t)
		}
		if strings.HasPrefix(t, "-X") && len(t) > 2 {
			return fmt.Sprintf("write-side flag %q rejected (GET-style probes only)", t)
		}
		for _, p := range curlWriteFlagPrefixes {
			if strings.HasPrefix(t, p) {
				return fmt.Sprintf("write-side flag %q rejected (GET-style probes only)", t)
			}
		}
		if strings.Contains(t, "://") && !strings.HasPrefix(t, "http://") && !strings.HasPrefix(t, "https://") {
			return fmt.Sprintf("non-http(s) URL %q rejected", t)
		}
	}
	return ""
}

func dockerGuard(argv []string) string {
	valueFlags := map[string]bool{
		"--host": true, "-H": true, "--context": true, "--format": true, "--filter": true,
		"-f": true, "--since": true, "--until": true, "--tail": true, "--last": true,
	}
	flat := map[string]bool{
		"ps": true, "images": true, "logs": true, "inspect": true, "stats": true,
		"version": true, "info": true, "top": true, "events": true, "port": true,
		"history": true, "diff": true,
	}
	nested := map[string]map[string]bool{
		"network": {"ls": true, "inspect": true},
		"volume":  {"ls": true, "inspect": true},
		"system":  {"info": true, "version": true, "df": true},
	}
	sub, idx := firstPositional(argv, valueFlags)
	if sub == "" {
		return "requires a read-only subcommand (ps/logs/inspect/stats/…)"
	}
	// logs -f/--follow 无限跟随（--tail 也拦不住 follow 语义）。
	if sub == "logs" {
		for i := 1; i < len(argv); i++ {
			if argv[i] == "-f" || argv[i] == "--follow" {
				return "logs -f/--follow streams forever (would eat the whole timeout); use --tail <N> instead"
			}
		}
	}
	if sub == "stats" && !hasFlag(argv, "--no-stream") {
		return "stats requires --no-stream (unbounded stream would eat the whole timeout budget)"
	}
	if sub == "events" && !hasFlag(argv, "--until") {
		return "events requires --until <ts> (unbounded stream would eat the whole timeout budget)"
	}
	if flat[sub] {
		return ""
	}
	if subs, ok := nested[sub]; ok {
		if idx+1 < len(argv) && !strings.HasPrefix(argv[idx+1], "-") && subs[argv[idx+1]] {
			return ""
		}
		return sub + " requires a read-only sub-subcommand (ls/inspect)"
	}
	return fmt.Sprintf("subcommand %q is not read-only (exec/run/… rejected)", sub)
}

func kubectlGuard(argv []string) string {
	valueFlags := map[string]bool{
		"--context": true, "--namespace": true, "-n": true, "--cluster": true, "--user": true,
		"--kubeconfig": true, "--selector": true, "-l": true, "--field-selector": true,
		"--output": true, "-o": true, "--container": true, "-c": true, "--sort-by": true,
		"--since": true, "--tail": true, "--limit": true, "--chunk-size": true,
	}
	flat := map[string]bool{
		"get": true, "describe": true, "logs": true, "top": true, "explain": true,
		"api-resources": true, "api-versions": true, "version": true, "diff": true, "cluster-info": true,
	}
	sub, idx := firstPositional(argv, valueFlags)
	if sub == "" {
		return "requires a read-only subcommand (get/describe/logs/top/…)"
	}
	// watch/follow 族流式旗标恒拒（get -w、logs -f 挂满预算）。
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-w" || t == "--watch" || t == "--watch-only" {
			return fmt.Sprintf("watch flag %q streams forever (rejected); poll instead", t)
		}
		if sub == "logs" && (t == "-f" || t == "--follow") {
			return "logs -f/--follow streams forever (would eat the whole timeout); use --tail=<N> for the last N lines"
		}
	}
	if flat[sub] {
		// Secret 材料面：get/describe secrets 会把凭证/证书内容倒进采集输出
		//（LLM 上下文与报告），与平台脱敏纪律直接冲突——只读面拒收，
		// 需要 Secret 内容的处置走审批面。
		for i := idx + 1; i < len(argv); i++ {
			t := argv[i]
			if valueFlags[t] {
				i++ // 值接旗标：跳过其值（-n prod 的 prod 不是资源词）
				continue
			}
			if strings.HasPrefix(t, "-") {
				continue
			}
			if t == "secret" || t == "secrets" {
				return fmt.Sprintf("resource %q carries secret material (rejected; approval path required for secret contents)", t)
			}
			break // 首个资源词即可判（多资源形态罕见且同样该拒）
		}
		return ""
	}
	if sub == "config" && idx+1 < len(argv) && argv[idx+1] == "view" {
		for i := idx + 2; i < len(argv); i++ {
			if argv[i] == "--raw" {
				return "config view --raw dumps client certificates/keys (rejected)"
			}
		}
		return ""
	}
	return fmt.Sprintf("subcommand %q is not read-only (exec/apply/delete/… rejected)", sub)
}

func argocdGuard(argv []string) string {
	sub, idx := firstPositional(argv, map[string]bool{"--server": true, "--port-forward-namespace": true})
	switch sub {
	case "version":
		return ""
	case "app":
		appSubs := map[string]bool{"list": true, "get": true, "diff": true, "history": true, "manifests": true}
		if idx+1 < len(argv) && appSubs[argv[idx+1]] {
			return ""
		}
		return "app requires list/get/diff/history/manifests (sync/rollback/restart are change actions)"
	case "":
		return "requires a read-only subcommand (version / app list|get|diff)"
	}
	return fmt.Sprintf("subcommand %q is not read-only", sub)
}

func gitlabRunnerGuard(argv []string) string {
	subs := map[string]bool{"list": true, "status": true, "verify": true, "version": true, "check": true}
	sub, _ := firstPositional(argv, nil)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

var rabbitValueFlags = map[string]bool{"-n": true, "--node": true, "-q": true, "--quiet": true, "--longnames": true}

func rabbitmqctlGuard(argv []string) string {
	subs := map[string]bool{
		"status": true, "cluster_status": true, "environment": true,
		"list_queues": true, "list_connections": true, "list_channels": true,
		"list_exchanges": true, "list_users": true, "list_vhosts": true,
		"list_policies": true, "list_operator_policies": true,
	}
	sub, _ := firstPositional(argv, rabbitValueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

func rabbitmqDiagnosticsGuard(argv []string) string {
	subs := map[string]bool{
		"cluster_status": true, "is_running": true, "check_running": true,
		"check_port_connectivity": true, "check_virtual_hosts": true,
		"listeners": true, "consumers": true, "queue_state": true,
		"check_local_alarms": true, "node_health_check": true,
	}
	sub, _ := firstPositional(argv, rabbitValueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

func systemctlGuard(argv []string) string {
	subs := map[string]bool{
		"status": true, "is-active": true, "is-enabled": true, "is-failed": true,
		"show": true, "cat": true, "list-units": true, "list-unit-files": true,
		"list-timers": true, "list-sockets": true, "list-dependencies": true, "list-jobs": true,
	}
	valueFlags := map[string]bool{"--host": true, "-H": true, "--type": true, "--state": true, "--property": true, "-p": true}
	sub, _ := firstPositional(argv, valueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

// journalMaintenance journal 维护写旗标（--vacuum 族之外的落盘/轮转面）。
var journalMaintenance = map[string]bool{
	"--rotate": true, "--flush": true, "--relinquish-variance": true,
}

func journalctlGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		if strings.HasPrefix(argv[i], "--vacuum") {
			return "--vacuum* deletes journal files (maintenance op, not read-only)"
		}
		if journalMaintenance[argv[i]] {
			return fmt.Sprintf("%q rotates/flushes journal files (maintenance op, not read-only)", argv[i])
		}
		if argv[i] == "-f" || argv[i] == "--follow" {
			return "-f/--follow streams forever (would eat the whole timeout); use a --since window with --no-pager"
		}
	}
	return ""
}

func sysctlGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-w" || argv[i] == "--write" {
			return "-w/--write mutates kernel parameters (rejected)"
		}
	}
	return ""
}

func opensslGuard(argv []string) string {
	subs := map[string]bool{"s_client": true, "x509": true, "version": true, "verify": true}
	valueFlags := map[string]bool{"-connect": true, "-servername": true, "-CAfile": true, "-cert": true, "-key": true}
	sub, _ := firstPositional(argv, valueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	if sub == "x509" {
		for i := 1; i < len(argv); i++ {
			if argv[i] == "-out" {
				return "x509 -out writes a file (rejected)"
			}
		}
	}
	return ""
}

// ipGuard 对象白名单 + 动作审计（2026-10-02 安全批）：此前只审对象不审动作，
// `ip link set eth0 down`/`ip addr add`/`ip route flush` 等变更动作直穿；
// 动作限 {show,list,get}（缺省即 show），batch 文件模式整体拒（文件内容绕审计）。
func ipGuard(argv []string) string {
	subs := map[string]bool{"addr": true, "link": true, "route": true, "neigh": true, "rule": true, "maddr": true}
	valueFlags := map[string]bool{"-n": true, "-N": true, "--netns": true}
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-b" || argv[i] == "-batch" || argv[i] == "-force" {
			return fmt.Sprintf("flag %q executes commands from a file, bypassing this audit (rejected)", argv[i])
		}
	}
	sub, idx := firstPositional(argv, valueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	// sub 之后首个位置参数 = 动作词（动作在其实参之前，查首个即可）
	action := ""
	for i := idx + 1; i < len(argv); i++ {
		t := argv[i]
		if strings.HasPrefix(t, "-") && t != "-" {
			if valueFlags[t] {
				i++
			}
			continue
		}
		action = t
		break
	}
	readActions := map[string]bool{"": true, "show": true, "list": true, "get": true}
	if !readActions[action] {
		return fmt.Sprintf("action %q mutates network state (rejected; read-only: show/list/get or none)", action)
	}
	return ""
}

// tailGuard -f/-F/--follow 流式跟随挂满预算（超时前颗粒无收）——指向有界形态。
func tailGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		switch argv[i] {
		case "-f", "-F", "--follow":
			return "tail -f/-F follows forever (would eat the whole timeout); use `tail -n <N> <file>` for the last N lines"
		}
	}
	return ""
}

// dmesgGuard -w/--follow 无限跟随拒（一次性快照默认形态放行）。
func dmesgGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-w" || argv[i] == "--follow" {
			return "dmesg -w/--follow follows forever (would eat the whole timeout); drop it for a one-shot snapshot"
		}
	}
	return ""
}

// lsofGuard -r/--repeat 循环采样拒。
func lsofGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-r" || t == "--repeat" || (strings.HasPrefix(t, "-r") && len(t) > 2) {
			return "lsof -r/--repeat loops forever (would eat the whole timeout); drop it for a one-shot snapshot"
		}
	}
	return ""
}

// pingGuard 无 -c/-w 的 ping 永久泛洪——要求显式有界形态（分离/附着计数皆可，
// `ping -c 3` 与 `ping -c3` 同义）。
func pingGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-c" || t == "-w" ||
			(strings.HasPrefix(t, "-c") && len(t) > 2) ||
			(strings.HasPrefix(t, "-w") && len(t) > 2) {
			return ""
		}
	}
	return "ping without -c/-w runs until killed; add a bound, e.g. `ping -c 3 <host>` or `ping -w 5 <host>`"
}

// numericRe 纯数字位置参数（采样间隔/次数）。
var numericRe = regexp.MustCompile(`^[0-9]+$`)

// samplingGuard vmstat/iostat/sar 的间隔采样语义：位置参数恰为一个纯数字
// （只有 interval 没有 count）→ 无限采样拒；无数字（单次快照）或
// interval+count 两数字（有界采样）放行。
func samplingGuard(argv []string) string {
	n := 0
	for i := 1; i < len(argv); i++ {
		if numericRe.MatchString(argv[i]) {
			n++
		}
	}
	if n == 1 {
		return "interval without a repeat count samples forever; add a count, e.g. `iostat -x 1 3` / `vmstat 1 5` / `sar -u 1 3`"
	}
	return ""
}

// sortGuard -o/--output 落盘（管道/stdout 输出不受影响）。
func sortGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-o" || t == "--output" || strings.HasPrefix(t, "--output=") {
			return fmt.Sprintf("flag %q writes a file (rejected)", t)
		}
	}
	return ""
}

// dateGuard -s/--set 改系统时钟（sudo 前缀下即生效）。
func dateGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-s" || t == "--set" || strings.HasPrefix(t, "--set=") {
			return fmt.Sprintf("flag %q changes the system clock (rejected)", t)
		}
	}
	return ""
}

// hostnameGuard 带位置参数 = 改主机名（sudo 下生效）；仅旗标形态放行。
func hostnameGuard(argv []string) string {
	if name, _ := firstPositional(argv, nil); name != "" {
		return fmt.Sprintf("hostname with an argument (%q) renames the host (flags only)", name)
	}
	return ""
}

// timedatectlGuard 只放行只读子命令（无参=status）。
func timedatectlGuard(argv []string) string {
	subs := map[string]bool{"status": true, "show": true, "list-timezones": true, "timesync-status": true, "show-properties": true}
	sub, _ := firstPositional(argv, nil)
	if sub != "" && !subs[sub] {
		return fmt.Sprintf("subcommand %q mutates clock/timezone (rejected; read-only: status/show/list-timezones/timesync-status)", sub)
	}
	return ""
}

// ethtoolGuard 网卡参数写旗标/破坏性自检黑名单（小写多为 show、大写多为 set，
// 大小写敏感逐一列出）。
var ethtoolWriteFlags = map[string]bool{
	"-s": true, "-A": true, "-C": true, "-G": true, "-K": true, "-L": true,
	"-X": true, "-W": true, "-r": true, "-p": true, "-w": true, "-f": true, "-t": true,
}
var ethtoolWriteFlagPrefixes = []string{
	"--change", "--pause", "--coalesce", "--set-ring", "--set-channels",
	"--rxfh", "--set-rxfh", "--offload", "--negotiate", "--identify",
	"--set-dump", "--flash", "--test", "--physical-loc",
}

func ethtoolGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if ethtoolWriteFlags[t] {
			return fmt.Sprintf("flag %q mutates NIC parameters / disruptive test (rejected)", t)
		}
		for _, p := range ethtoolWriteFlagPrefixes {
			if strings.HasPrefix(t, p) {
				return fmt.Sprintf("flag %q mutates NIC parameters / disruptive test (rejected)", t)
			}
		}
	}
	return ""
}

// kafkaGuard kafka 脚本族：读旗标必须显式，写旗标黑名单拦截。
func kafkaGuard(bin string, argv []string) string {
	kind := strings.TrimSuffix(strings.TrimPrefix(bin, "kafka-"), ".sh")
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		switch kind {
		case "consumer-groups":
			if t == "--reset-offsets" || t == "--execute" || t == "--delete-offsets" {
				return fmt.Sprintf("flag %q changes consumer state (rejected)", t)
			}
		case "topics":
			if t == "--create" || t == "--alter" || t == "--delete" {
				return fmt.Sprintf("flag %q mutates topics (rejected)", t)
			}
		case "configs":
			if t == "--alter" || t == "--add" || t == "--delete" {
				return fmt.Sprintf("flag %q mutates configs (rejected)", t)
			}
		}
	}
	switch kind {
	case "consumer-groups":
		if !hasFlag(argv, "--describe", "--list", "--state") {
			return "requires --describe/--list/--state"
		}
	case "topics":
		if !hasFlag(argv, "--describe", "--list") {
			return "requires --describe/--list"
		}
	case "log-dirs":
		if !hasFlag(argv, "--describe") {
			return "requires --describe"
		}
	case "configs":
		if !hasFlag(argv, "--describe", "--all") {
			return "requires --describe"
		}
	}
	return ""
}

func hasFlag(argv []string, flags ...string) bool {
	for i := 1; i < len(argv); i++ {
		for _, f := range flags {
			if argv[i] == f {
				return true
			}
		}
	}
	return false
}

// keyList map 键排序串（错误信息可复现；false 值条目跳过）。
func keyList(m map[string]bool) string {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			keys = append(keys, k)
		}
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return strings.Join(keys, "/")
}

func cloneMap(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ---- 执行与结果 ----

// rcMarker 退出码回传标记。后缀 `; echo; echo __BQ_RC_$?` 里的分号与 $? 在
// 受审命令之外、由本工具拼接，不构成注入面；前置裸 echo 保证标记恒在行首。
const rcMarker = "__BQ_RC_"

var rcLineRe = regexp.MustCompile(`(?m)^__BQ_RC_(-?\d+)\s*$`)

// 输出上限：尾部截断（错误尾部对排障更有价值；长清单由调用方自行 pipe
// head/tail 控量）。
const (
	maxOutBytes = 32 * 1024
	maxOutLines = 400
)

// buildReadonlyScript 受审命令的执行脚本形态：`{ cmd\n} 2>&1` 组级合并 stderr
// ——mysql 连不上/sudo 要密码/redis-cli 拒连等失败原因全走 stderr，丢弃=LLM
// 盲诊空猜。组重定向（而非逐段 2>&1）使 stderr 免疫下游 grep/tail 过滤
// （`redis-cli INFO | grep memory` 连不上时错误文本不再被 grep 滤掉）。重定向
// 由工具在受审之后拼接，不构成注入面；`}` 前置换行保证组闭合词恒在命令位
// （段内未引号 `}` 只可能是参数——出现在 `|` 后命令位的形态已被分段白名单
// 拒绝）。exit_code 语义 = 管道末段退出码（POSIX sh 无 pipefail，首段失败经
// 合并后的 stderr 文本可见）。cmd 已过 validateReadonly（无换行/行接续）。
func buildReadonlyScript(cmd string) string {
	return "{ " + cmd + "\n} 2>&1; echo; echo " + rcMarker + "$?"
}

// clampTimeout timeout_seconds 钳制（5-60s）。
func clampTimeout(n int) int { return min(max(n, 5), 60) }

// readTimeoutSeconds timeout_seconds 入参解析：schema 为 string，但 LLM 常传
// 数字形态（JSON number → float64 / int）——数字宽容收下、非数字串显式报错
// （静默回落缺省 30s 会让「要 60s」的调用悄悄变 30s）。缺省/空串 → 30。
func readTimeoutSeconds(req mcp.CallToolRequest) (int, error) {
	v, ok := req.GetArguments()["timeout_seconds"]
	if !ok || v == nil {
		return 30, nil
	}
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 30, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, errors.New("invalid timeout_seconds (integer 5-60 expected)")
		}
		return clampTimeout(n), nil
	case float64:
		return clampTimeout(int(t)), nil
	case int:
		return clampTimeout(t), nil
	default:
		return 0, errors.New("invalid timeout_seconds (integer 5-60 expected)")
	}
}

// execSingleFn 执行槽位（可注入）：host 上一条命令，返回 stdout（超时路径为
// 已收部分输出，错误串恒含 "timed out"——本地 BatchLocalStatus 无错误概念，
// 合成同串保持两路同形态）。timeout 上限 60s 由 Batch/BatchLocal 的总预算钳制。
var execSingleFn = func(host, script string, timeoutSec int) (string, error) {
	if isLocalFn(host) {
		outs, timedOut := sshx.BatchLocalStatus(host, []string{script}, timeoutSec)
		if len(timedOut) > 0 && timedOut[0] {
			return outs[0], errors.New("timed out")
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
	outs, err := conn.Batch(host, []string{script}, timeoutSec, delim)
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
// 后缀）→ 执行 → 解析退出码与尾部截断。超时（错误串含 "timed out"）回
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
			return mcp.NewToolResultText(errText(verr.Error())), nil
		}
		// 与固定十工具不同，这里不做 check_host 预检：本工具的执行本身就是一次
		// 拨号，失败时错误串等价（SSH batch to %s failed: ...）；预检只会把每次
		// 调用的握手次数翻倍（一次诊断多轮调用，成本可观）。固定工具保留预检
		// 是既有行为契约，runner 无此包袱。
		timeout, terr := readTimeoutSeconds(req)
		if terr != nil {
			return mcp.NewToolResultText(errText(terr.Error())), nil
		}
		out, xerr := execSingleFn(host, buildReadonlyScript(strings.TrimSpace(cmd)), timeout)
		if xerr != nil {
			if strings.Contains(xerr.Error(), "timed out") {
				_, partial := parseRCMarker(out)
				capped, _ := tailCap(partial)
				return mcp.NewToolResultText(marshalStr(runReadonlyPayload{
					Command: strings.TrimSpace(cmd), Output: capped, TimedOut: true,
				})), nil
			}
			return mcp.NewToolResultText(errText(xerr.Error())), nil
		}
		exitCode, out := parseRCMarker(out)
		out, truncated := tailCap(out)
		return mcp.NewToolResultText(marshalStr(runReadonlyPayload{
			Command: strings.TrimSpace(cmd), Output: out, ExitCode: exitCode, Truncated: truncated,
		})), nil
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
// "timed out" 错误串合成返回，部分结果随返回值带回。定界符每批随机
// （sshx.RandomDelimiter）——echo/grep 命中固定常量即打爆整批的碰撞面归零。
var execMultiFn = func(host string, scripts []string, timeoutSec int) ([]string, error) {
	if isLocalFn(host) {
		outs, timedOut := sshx.BatchLocalStatus(host, scripts, timeoutSec)
		for _, to := range timedOut {
			if to {
				return outs, errors.New("timed out")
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
	return conn.Batch(host, scripts, timeoutSec, delim)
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
			return mcp.NewToolResultText(errText(fmt.Sprintf(
				"commands must contain 1-%d entries, got %d", maxBatchCommands, len(cmds)))), nil
		}
		for i, c := range cmds {
			if verr := validateReadonly(c); verr != nil {
				return mcp.NewToolResultText(errText(fmt.Sprintf("commands[%d] %v", i, verr))), nil
			}
		}
		timeout, terr := readTimeoutSeconds(req)
		if terr != nil {
			return mcp.NewToolResultText(errText(terr.Error())), nil
		}
		scripts := make([]string, len(cmds))
		for i, c := range cmds {
			scripts[i] = buildReadonlyScript(strings.TrimSpace(c))
		}
		outs, xerr := execMultiFn(host, scripts, timeout)
		timedOutBatch := xerr != nil && strings.Contains(xerr.Error(), "timed out")
		if xerr != nil && !timedOutBatch {
			return mcp.NewToolResultText(errText(xerr.Error())), nil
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
		return mcp.NewToolResultText(marshalStr(runReadonlyBatchPayload{Results: results})), nil
	}
}
