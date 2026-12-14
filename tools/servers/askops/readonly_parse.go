// 只读命令词法层（自 readonly.go 拆出）：引号态感知的管道分段与 argv 切分、结构性
// 拒绝（命令替换/重定向/控制字符）、旗标值提取等解析助手。
package askops

import (
	"fmt"
	"regexp"
	"strings"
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
			switch r {
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case '\\':
				if i+1 >= len(runes) {
					return nil, fmt.Errorf("trailing backslash in command")
				}
				b.WriteRune(runes[i+1])
				i++
			case ' ', '\t':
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
func structuralReject(cmd string) string { return structuralScan(cmd, true) }

// structuralScan 引号感知结构扫描单源（readonly/approved 双口径共用，2026-10-03
// 复用批收敛——此前两份 ~55 行镜像只差三处策略）：
//   - plainOnly=true（只读面）：引号外 ; & < > 一律拒（注入守卫）；
//   - plainOnly=false（受审面）：; & < > 是审批文本的合法组成（tune 类处方天然
//     需要 `echo ... > /etc/sysctl.d/...`），放行；
//   - 双面同拒：命令替换面（反引号与 $(，双引号内恒拒）、控制字符、未闭合引号、
//     行接续反斜杠。
//
// 错误串带命中点上下文片段；控制字符文案按面区分（只读=injection guard /
// 受审=one plain command per entry）。
func structuralScan(cmd string, plainOnly bool) string {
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
			if plainOnly {
				return "control character in command (injection guard)"
			}
			return "control character in command (one plain command per entry)"
		}
		switch r {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case ';', '&', '<', '>':
			if plainOnly {
				return fmt.Sprintf("forbidden %q near %q (injection guard: only plain pipelines accepted; quote it if it is literal data)", string(r), quoteCtx(i))
			}
		case '`':
			return fmt.Sprintf("forbidden backtick near %q (command substitution)", quoteCtx(i))
		case '$':
			if i+1 < len(runes) && runes[i+1] == '(' {
				return fmt.Sprintf("forbidden $( near %q (command substitution)", quoteCtx(i))
			}
		}
	}
	if inSingle || inDouble {
		return "unterminated quote in command"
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
	// macOS 只读事实（Darwin 无 /proc；vm_stat/sw_vers/ioreg 是主力采集面）
	"vm_stat": true, "sw_vers": true, "ioreg": true,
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
			if after, ok := strings.CutPrefix(t, f+"="); ok {
				return after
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
	"helm":                 helmGuard,
	"kubeadm":              kubeadmGuard,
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
	// macOS 只读面（Darwin 诊断主力；写子命令/流式形态逐条拦）
	"top":       topGuard,
	"launchctl": launchctlGuard,
	"log":       macLogGuard,
	"diskutil":  diskutilGuard,
	"pmset":     pmsetGuard,
	"csrutil":   csrutilGuard,
}

var kafkaBinRe = regexp.MustCompile(`^kafka-(consumer-groups|topics|log-dirs|get-offsets|broker-api-versions|configs)\.sh$`)

// envAssignRe 形如 VAR=VALUE 的前导环境赋值（LC_ALL=C grep …）：跳过后审真实
// argv[0]；赋值进环境无执行面，语义仍是只读。
var envAssignRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
