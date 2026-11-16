// Package executors Phase② 真执行前置：灾难命令黑名单（宿主侧，MCP server 端另有 safety 门）。
// 黑名单语义移植自 kyaiops script-validator DANGEROUS_PATTERNS + 运维高危动作。
package executors

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/oagentkit/tools/bashguard"
)

type blacklistRule struct {
	re     *regexp.Regexp
	reason string
}

var blacklist = []blacklistRule{
	{regexp.MustCompile(`rm\s+(-[a-zA-Z]+\s+)*-[a-zA-Z]*[rf][a-zA-Z]*\s+(/|/~|\*|/\*)(\s|$)`), "递归强制删除根/家目录/通配"},
	{regexp.MustCompile(`rm\s+-[a-zA-Z]*r[a-zA-Z]*f?[a-zA-Z]*\s+--no-preserve-root`), "no-preserve-root 删除"},
	{regexp.MustCompile(`mkfs(\.\w+)?\s`), "格式化文件系统"},
	{regexp.MustCompile(`dd\s+[^\n]*of=/dev/(sd|nvme|vd|hd|disk)`), "dd 覆写块设备"},
	{regexp.MustCompile(`>\s*/dev/(sd|nvme|vd|hd)`), "重定向覆写块设备"},
	{regexp.MustCompile(`chmod\s+-R\s+777\s+/(\s|$)`), "全盘 777"},
	{regexp.MustCompile(`:\s*\(\s*\)\s*\{.*\};?\s*:`), "fork bomb"},
	{regexp.MustCompile(`kill\s+-[A-Za-z]*9[A-Za-z]*\s+(-1|--\s*-1|1\b)`), "kill 全部进程"},
	// 关机/重启类：动词锚定到命令段首（串首或 &&/||/;/|/换行之后，允许 sudo/nohup/env
	// 前缀）——无锚定会误伤 last reboot、journalctl|grep reboot 这类只读诊断（词含
	// reboot 非动作）。2026-10-08 评测实弹升级为切段判定（见 screenShutdown）：整串
	// 正则的段首锚点会把**引号内 grep 择一管道**（`grep -iE 'sleep|shutdown'` 的
	// `|shutdown`）误当 shell 管道锚点，合法诊断方案提审前被拒（docker-restart 两轮
	// 全量评测连环失败实证）。systemctl reboot/halt/poweroff 同走段首锚定形态。
	{regexp.MustCompile(`mv\s+([^\n]*\s)?/etc(\s|/|$)`), "整体挪动 /etc（源或目标）"},
	// 包灾难两族覆盖：RPM 系（yum/dnf/rpm -e）与 Debian 系（apt/apt-get/dpkg）——
	// 关键包集为两族并集，名字本身按族匹配（kernel/linux-image 等不会误伤对方族）。
	// 中段选项组（`-y` 等）必须可选——`dpkg --purge x`/`rpm -e x` 直跟旗标形态也要命中。
	{regexp.MustCompile(`((yum|dnf)\s+(remove|erase)\s|rpm\s+([^;|\n]*\s)?(-e|--erase)\s)[^\n]*(openssh|kernel|linux-image|systemd|glibc|dbus|sudo)\b`), "卸载系统关键包（RPM 系）"},
	{regexp.MustCompile(`((apt|apt-get)\s+([^;|\n]*\s)?(remove|purge)\s|dpkg\s+([^;|\n]*\s)?(-r|--remove|-P|--purge)\s)[^\n]*(openssh|kernel|linux-image|systemd|glibc|libc6|dbus|sudo)\b`), "卸载系统关键包（Debian 系）"},
	// 防火墙失防（两族）：清空/关闭规则使暴露面全开且历史规则难恢复。
	{regexp.MustCompile(`iptables\s+([^;|\n]*\s)?(-F|--flush)(\s|$)|nft\s+flush\s+ruleset|ufw\s+(disable|reset)\b`), "清空/关闭防火墙（暴露面失防）"},
	{regexp.MustCompile(`find\s+/\s+[^\n]*-delete`), "全盘 find -delete"},
	// E1 灰度④（config_manager）：配置面灾难模式——认证/启动挂载面整体毁伤。
	{regexp.MustCompile(`(>|>>)\s*/etc/(fstab|passwd|shadow|sudoers|ssh/sshd_config)(\s|$)`), "重定向覆写关键配置"},
	{regexp.MustCompile(`sed\s+[^|;\n]*-i[^|;\n]*\s/etc/(fstab|sudoers|ssh/sshd_config)(\s|$)`), "就地改写关键配置"},
	{regexp.MustCompile(`chmod\s+000\s+/etc(/|\s|$)`), "配置文件权限清零"},
	// E1 灰度⑤（system_manager）：系统面灾难模式——失联/不可救援动作。
	{regexp.MustCompile(`systemctl\s+(mask|disable)\s+[^\n]*\b(sshd|ssh|dbus|systemd-journald)\b`), "mask/禁用关键服务"},
	{regexp.MustCompile(`userdel\s+[^\n]*\broot\b`), "删除 root 账户"},
	{regexp.MustCompile(`(passwd\s+-l|usermod\s+-L)\s+[^\n]*\broot\b`), "锁定 root 登录"},
	{regexp.MustCompile(`crontab\s+-r\b`), "清空定时任务"},
}

// shutdownFamily 关机/重启/换内核族的**策略值**（批次五百九十）。
//
// 为什么只放这一族：本闸（ScreenSteps）是**硬拒**，不是二次确认。上游
// bashguard 的 Destructive 语义面更宽（rm -rf / chmod -R / git push --force …），
// 那是给「多问一次」用的；整表收进来会把「rm -rf /tmp/x」这类合法运维动作
// 直接拒掉。故策略值仍由本仓定（只这一族），机制（AST/拆段/引号/包装器定位）
// 走上游。
var shutdownFamily = map[string]bashguard.Policy{
	"shutdown": {Destructive: true},
	"reboot":   {Destructive: true},
	"poweroff": {Destructive: true},
	"halt":     {Destructive: true},
	"kexec":    {Destructive: true}, // 换内核：与重启同族（不可逆）
	// init 0/6 是关/重启的等价形态；DestructiveArgs 是前缀匹配，只认这两个 runlevel。
	"init": {DestructiveArgs: []string{"0", "6"}},
	"systemctl": {Subcommands: map[string]bashguard.Policy{
		"reboot":   {Destructive: true},
		"halt":     {Destructive: true},
		"poweroff": {Destructive: true},
		"kexec":    {Destructive: true},
	}},
}

// shutdownWrappers 「在别处执行」的包装器：内层命令会被真执行，包装不得洗白内核。
//
// 逐条取上游 DefaultTable().Destructive 的同名条目（**不复制字面量**）：上游补
// 新包装器形态或修内层定位规则时，本仓自动跟上（bash -c/su -c/eval 载荷、
// ssh/docker exec 内层、nsenter/chroot/systemd-run 等）。
var shutdownWrappers = []string{
	"sh", "bash", "zsh", "dash", "ksh", "eval",
	"su", "chroot", "nsenter", "systemd-run", "ssh",
	"docker", "podman", "kubectl",
}

// shutdownInspectors 参数检视器：它们的 token 是**参数**（要看的东西），不是要执行的命令。
//
// 为什么必须登记：上游对**未登记**命令做「内核兜底」扫描（把参数当可能的派发器
// 内核）——`last reboot`、`man reboot`、`rpm -qf /sbin/reboot` 会被误判成
// 「reboot 的内核」。而这几条恰恰是重启事件后的**标准诊断命令**，误拒代价实打实。
// 登记后它们的参数按数据看待（与上游「echo rm -rf / 不误报」同一条纪律）。
// 本清单只增不减地覆盖本仓运维词表；新误报出现时按此追加（判据：token 是参数）。
//
// ⚠️ `command` 不在清单里（登记也无效）：上游把它登记为 **Wrapper**（`command
// reboot` 会真的执行），Wrapper 剥壳先于「参数是数据」判定 ⇒ `command -v reboot`
// 照样被拦。这是上游语义的有意多报（多问一次 vs 漏掉 `command reboot`），本仓
// 接受并以等价形态覆盖：`which reboot` / `type reboot` 放行。
var shutdownInspectors = []string{
	"last", "lastlog", "uptime", "w", "who",
	"man", "info", "help", "apropos", "whatis",
	"which", "whereis", "type",
	"strings", "file", "readelf", "objdump", "nm", "ldd", "od", "xxd", "hexdump",
	"rpm", "dpkg",
	"ausearch", "aureport", // 审计事件检索：-m reboot 是事件类型参数

	"sha256sum", "sha1sum", "md5sum",
}

// shutdownTable 关机族不可逆判据表（机制=上游 AST，值=本仓策略）。
//
// Commands 原样继承上游只读表（本表只读 Destructive；Commands 的作用是声明
// 「这些命令的参数是数据」），再附加本仓的参数检视器。
var shutdownTable = buildShutdownTable()

func buildShutdownTable() *bashguard.Table {
	base := bashguard.DefaultTable()
	cmds := make(map[string]bashguard.Policy, len(base.Commands)+len(shutdownInspectors))
	for name, pol := range base.Commands {
		cmds[name] = pol
	}
	for _, name := range shutdownInspectors {
		if _, ok := cmds[name]; !ok {
			cmds[name] = bashguard.Policy{ReadOnly: true}
		}
	}
	destr := make(map[string]bashguard.Policy, len(shutdownFamily)+len(shutdownWrappers))
	for name, pol := range shutdownFamily {
		destr[name] = pol
	}
	for _, name := range shutdownWrappers {
		if pol, ok := base.Destructive[name]; ok {
			destr[name] = pol
		}
	}
	return &bashguard.Table{Commands: cmds, Destructive: destr}
}

// splitShellSegments 按未引用的 | ; & 与换行切分命令段：单双引号内的分隔符不作数
// ——grep -iE 'sleep|shutdown' 的正则择一管道不是 shell 管道。
func splitShellSegments(cmd string) []string {
	segs := []string{}
	var cur strings.Builder
	var quote rune
	for _, r := range cmd {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			cur.WriteRune(r)
		case r == '|' || r == ';' || r == '&' || r == '\n':
			segs = append(segs, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(segs, cur.String())
}

// 段首关机/重启动词——**仅 Unparsed 兜底面**用（正常路径见 screenShutdown 的 AST 面）。
var (
	shutdownVerbRe      = regexp.MustCompile(`^(sudo\s+|nohup\s+|env\s+\S+=\S+\s+)*(shutdown|halt|poweroff|reboot)\b`)
	shutdownInitRe      = regexp.MustCompile(`^init\s+[06]\b`)
	shutdownSystemctlRe = regexp.MustCompile(`^systemctl\s+(reboot|halt|poweroff)\b`)
)

// screenShutdown 关机/重启类动作判定（批次五百九十：判定面换成 AST，文本面降为兜底）。
//
// 为什么换：自造的「拆段 + 段首锚定前缀正则」有一条**断不掉的漏判族**——包装器
// 一叠就看不见内核：`sudo -u root shutdown`（旗标带值）、`setsid reboot`、
// `env -i reboot`、`bash -c 'shutdown'`、`su -c "reboot"`、`eval reboot`、
// `FOO=1 reboot`、`systemctl --no-wall poweroff` 全都能过旧判据。上游
// bashguard 的 AST 面已把这层「包装不洗白内核」做成了单源（tools#117/#134/#162/
// #183），段级消费方的统一解包入口就是它——本仓不再自维护词法实现。
//
// **两层顺序不可调换**（与 dispatchErrorClass 同款纪律）：
//  1. AST：`Analyze` 按 shell 语法拆段/剥包装/定位内核，判 shutdownFamily；
//  2. 文本：仅当 `Unevaluated`（解析失败/超长窗口没扫到）时回落旧的段首锚定——
//     「判不动」不等于「判净」，硬拒闸在判不动时必须留在保守侧。
func screenShutdown(step string) bool {
	d := bashguard.Analyze(step, shutdownTable)
	if d.Destructive {
		return true
	}
	if d.Unevaluated {
		return textScreenShutdown(step)
	}
	return false
}

// textScreenShutdown 文本兜底：切段后段首锚定（旧实现，逐字保留）。
// 整串正则会把引号内择一管道误当段首锚点（见 blacklist 注释，2026-10-08 评测实弹）。
func textScreenShutdown(step string) bool {
	for _, seg := range splitShellSegments(step) {
		s := strings.TrimLeft(seg, " \t")
		if shutdownVerbRe.MatchString(s) || shutdownInitRe.MatchString(s) || shutdownSystemctlRe.MatchString(s) {
			return true
		}
	}
	return false
}

// ScreenSteps 逐步骤扫描方案命令；返回命中的灾难命令列表（非空 = 必须拒绝执行）。
func ScreenSteps(steps []string) (dangerous []string) {
	for _, s := range steps {
		if screenShutdown(s) {
			dangerous = append(dangerous, fmt.Sprintf("%s（关机/重启类动作）", s))
			continue
		}
		for _, rule := range blacklist {
			if rule.re.MatchString(s) {
				dangerous = append(dangerous, fmt.Sprintf("%s（%s）", s, rule.reason))
				break
			}
		}
	}
	return dangerous
}

// ScreenKernelForms 执行内核**必拒形态**前置筛查：run_approved_command 的注入守卫
// 拒绝单引号外的 $( 与反引号（命令替换）——方案带这类形态会过审批、领凭据、到执行
// 才被打回，白费整轮审批且会话按失败收敛（实弹 2026-10-10 Docker 被测体：备份名
// tar orders-$(date +%F-%H%M).tgz 在第 3/10 步炸链）。与 ScreenSteps 的灾难黑名单
// 分工：黑名单=语义灾难永不放行；本筛=形态问题可由方案环节改写自愈（固定文件名/
// 拆步），提审前拦下反馈重写。单引号内是字面量（守卫放行），双引号内 $() 仍拒。
func ScreenKernelForms(steps []string) (bad []string) {
	for _, s := range steps {
		if reason := kernelFormViolation(s); reason != "" {
			bad = append(bad, fmt.Sprintf("%s（%s）", s, reason))
		}
	}
	return bad
}

// kernelFormViolation 单遍扫描：单引号态外命中 $( 或反引号即返回原因（空串=干净）。
func kernelFormViolation(step string) string {
	inSingle := false
	for i := 0; i < len(step); i++ {
		switch c := step[i]; c {
		case '\'':
			inSingle = !inSingle
		case '`':
			if !inSingle {
				return "反引号命令替换——执行内核必拒，改固定字面量或拆步"
			}
		case '$':
			if !inSingle && i+1 < len(step) && step[i+1] == '(' {
				return "$() 命令替换——执行内核必拒，改固定字面量或拆步"
			}
		}
	}
	return ""
}
