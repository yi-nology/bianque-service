// Package executors Phase② 真执行前置：灾难命令黑名单（宿主侧，MCP server 端另有 safety 门）。
// 黑名单语义移植自 kyaiops script-validator DANGEROUS_PATTERNS + 运维高危动作。
package executors

import (
	"fmt"
	"regexp"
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
	// 关机/重启类：动词锚定到命令段首（串首或 &&/||/;/|/换行之后，允许 sudo/nohup/env 前缀）——
	// 无锚定会误伤 last reboot、journalctl|grep reboot 这类只读诊断（词含 reboot 非动作）。
	// systemctl reboot/halt/poweroff 是独立动词形态，单独无锚定匹配（systemctl+动词无歧义）。
	{regexp.MustCompile(`(^|[;&|]\s*|\n\s*)((sudo|nohup)\s+|env\s+\S+=\S+\s+)*(shutdown|halt|poweroff|reboot|init\s+[06])\b`), "关机/重启类动作"},
	{regexp.MustCompile(`systemctl\s+(reboot|halt|poweroff)\b`), "关机/重启类动作（systemctl）"},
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

// ScreenSteps 逐步骤扫描方案命令；返回命中的灾难命令列表（非空 = 必须拒绝执行）。
func ScreenSteps(steps []string) (dangerous []string) {
	for _, s := range steps {
		for _, rule := range blacklist {
			if rule.re.MatchString(s) {
				dangerous = append(dangerous, fmt.Sprintf("%s（%s）", s, rule.reason))
				break
			}
		}
	}
	return dangerous
}
