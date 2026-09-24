// Package upgradeassessor 提供「OS 升级评估」MCP server（4 个只读清单采集工具）。
//
// Python 真相源：Python 基线仓 upgrade-assessor/{tools.py,common.py}——4 张命令表
// 逐字移植（tripwire 测试强制）；执行语义与 ask-ops 同源（同一 common.py 血统）：
// check_host（sshx.CheckHost）→ is_local 分流本地/SSH 批量 → {"error": ...} 裸错误
// 信封 → get_system_inventory 附加 system_type（platform.DetectSystemType）。
//
// stdout 纯净铁律同全仓：日志只进 stderr。
package upgradeassessor

import (
	"context"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/tools/platform"
	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"

	"github.com/mark3labs/mcp-go/mcp"
)

// 命令表：upgrade-assessor/tools.py:6-49 逐字复制为基（tripwire 对照 tools.py），
// 另做双包族/非麒麟兜底扩展（package_count/key_packages/activation/yum_repos，
// 见测试 goExtendedSegments）——麒麟专属段保留，Debian 系补 dpkg 对应段。
var hardwareCmds = []cmdEntry{
	{"cpu", "lscpu 2>/dev/null || cat /proc/cpuinfo | head -30"},
	{"memory", "free -h; echo '==='; cat /proc/meminfo | head -10"},
	{"disk", "lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINT 2>/dev/null; echo '==='; df -h"},
	{"lvm", "ls /dev/mapper/ 2>/dev/null; echo '==='; cat /proc/mounts 2>/dev/null | grep -i mapper"},
	{"network_adapters", "lspci -nn 2>/dev/null | grep -i ether; echo '==='; ip -br link 2>/dev/null || ip link show"},
	{"usb_devices", "lsusb 2>/dev/null || echo 'no lsusb'"},
	{"virtualization", "systemd-detect-virt 2>/dev/null || echo 'unknown'; echo '==='; cat /sys/class/dmi/id/product_name 2>/dev/null || echo 'no dmi'; echo '==='; cat /sys/class/dmi/id/sys_vendor 2>/dev/null"},
}

var systemCmds = []cmdEntry{
	{"os_version", "cat /etc/kylin-release 2>/dev/null || cat /etc/os-release 2>/dev/null"},
	{"kernel", "uname -a"},
	{"cmdline", "cat /proc/cmdline 2>/dev/null"},
	{"boot_mode", "ls /sys/firmware/efi >/dev/null 2>&1 && echo 'UEFI' || echo 'BIOS'; mokutil --sb-state 2>/dev/null || echo 'no mokutil'"},
	{"enabled_services", "systemctl list-unit-files --state=enabled --type=service 2>/dev/null | head -50"},
	{"package_count", "rpm -qa 2>/dev/null | wc -l; echo '==='; dpkg -l 2>/dev/null | grep -c '^ii'"},
	{"kernel_modules", "lsmod 2>/dev/null"},
	{"kernel_parameters", "sysctl -a 2>/dev/null | head -100"},
	{"key_packages", "rpm -q kernel kylin-release glibc openssl systemd kyupgrade kylin-pkgchecker extuner 2>/dev/null; echo '==='; dpkg-query -W -f='${Package} ${Version}\n' linux-image-generic linux-image openssh-server systemd libc6 dbus sudo 2>/dev/null | head -10"},
	{"environment", "cat /etc/environment 2>/dev/null; echo '==='; cat /etc/profile.d/*.sh 2>/dev/null | head -50"},
	{"sshd_config", "grep -v '^#' /etc/ssh/sshd_config 2>/dev/null | grep -v '^$'"},
	{"crontab", "crontab -l 2>/dev/null || echo 'no crontab'; echo '==='; systemctl list-timers --all 2>/dev/null | head -20"},
	{"activation", "if [ -f /etc/kylin-release ] || grep -qi kylin /etc/os-release 2>/dev/null; then ls -la /etc/.kyhwid 2>/dev/null && echo 'kyhwid exists' || echo 'no kyhwid'; echo '==='; kylin-system-verify 2>/dev/null || echo 'no kylin-system-verify'; else echo 'non-kylin platform: activation check not applicable'; fi"},
	{"glibc_version", "ldd --version 2>/dev/null | head -1; echo '==='; ldconfig -p 2>/dev/null | wc -l"},
	{"nkvers", "nkvers 2>/dev/null || echo 'no nkvers'"},
	{"yum_repos", "cat /etc/yum.repos.d/*.repo 2>/dev/null || echo 'no repo files'; echo '==='; grep -rh '^deb ' /etc/apt/sources.list /etc/apt/sources.list.d/ 2>/dev/null || echo 'no apt sources'"},
	{"grub_config", "cat /etc/default/grub 2>/dev/null || echo 'no /etc/default/grub'"},
	{"disk_free_mb", "df -m / 2>/dev/null | tail -1 | awk '{print $4}'"},
	{"root_sudo", "id -u; echo '==='; command -v sudo >/dev/null 2>&1 && echo yes || echo no"},
}

var networkCmds = []cmdEntry{
	{"firewall", "cat /proc/net/ip_tables_names 2>/dev/null || echo 'no iptables'; echo '==='; systemctl is-active firewalld 2>/dev/null && firewall-cmd --state 2>/dev/null || echo 'no firewalld'; echo '==='; lsmod 2>/dev/null | grep -E 'iptable|nf_tables|ip6table' || echo 'no netfilter modules'"},
}

var securityCmds = []cmdEntry{
	{"security_switch", "security-switch --get 2>/dev/null || echo 'no security-switch'"},
	{"selinux", "getenforce 2>/dev/null || echo 'no selinux'; sestatus 2>/dev/null"},
	{"apparmor", "cat /sys/module/apparmor/parameters/enabled 2>/dev/null; echo '==='; ls /sys/kernel/security/apparmor/ 2>/dev/null || echo 'no apparmor securityfs'"},
	{"audit", "systemctl is-active auditd 2>/dev/null; echo '==='; systemctl is-enabled auditd 2>/dev/null"},
	{"auth", "cat /etc/pam.d/system-auth 2>/dev/null || cat /etc/pam.d/common-auth 2>/dev/null; echo '==='; cat /etc/nsswitch.conf 2>/dev/null | grep passwd"},
	{"disk_encryption", "lsblk -o NAME,FSTYPE 2>/dev/null | grep -i crypto || echo 'no crypto partition'; echo '==='; ls /dev/mapper/ 2>/dev/null | grep -i luks || echo 'no luks mapper'"},
	{"third_party_security", "systemctl list-units --type=service --state=running 2>/dev/null | grep -iE 'edr|hids|ids|clam|sophos|kaspersky|symantec|trend|360|huorong|sangfor|topsec|venustech|iie|antivirus' || echo 'no third-party security software detected'"},
}

type cmdEntry struct {
	Key string
	Cmd string
}

// execBatch 组合层执行：is_local 分流 BatchLocal / Dial+Batch（Python
// upgrade-assessor/common.py 与 ask-ops 同血统的 ssh_exec_batch 语义——Dial 失败
// 补 Python 外层错误壳）。注入点供测试。
var (
	checkHostF = sshx.CheckHost
	execBatchF = execBatch
)

func execBatch(host string, cmds []string, timeout int) ([]string, error) {
	if sshx.IsLocal(host) {
		return sshx.BatchLocal(host, cmds, timeout), nil
	}
	conn, err := sshx.Dial(host, timeout)
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %w", host, err)
	}
	defer func() { _ = conn.Close() }()
	return conn.Batch(host, cmds, timeout, sshx.BatchDelim)
}

// errPayload 裸错误信封（{"error": "..."}，非 terminal 三信封——与 Python dict 返回对齐）。
func errPayload(err error) string {
	return result.Marshal(struct {
		Error string `json:"error"`
	}{Error: err.Error()})
}

// runSelected 通用执行：check_host → 批量 → 键值映射（tools.py 各工具同构）。
func runSelected(host string, table []cmdEntry) (map[string]string, error) {
	if err := checkHostF(host); err != nil {
		return nil, err
	}
	cmds := make([]string, len(table))
	for i, e := range table {
		cmds[i] = e.Cmd
	}
	outs, err := execBatchF(host, cmds, 30)
	if err != nil {
		return nil, err
	}
	inv := make(map[string]string, len(table))
	for i, e := range table {
		inv[e.Key] = outs[i]
	}
	return inv, nil
}

func invResult(inv map[string]string) string { return result.Marshal(inv) }

// deriveSystemType Python: return {"system_type": _detect_system_type(inv["os_version"]), **inv}
// （system_type 在前；os_version 缺失时 DetectSystemType("") = "unknown"）。
func deriveSystemType(inv map[string]string) map[string]string {
	out := map[string]string{"system_type": platform.DetectSystemType(inv["os_version"])}
	for k, v := range inv {
		out[k] = v
	}
	return out
}

func invError(err error) string { return errPayload(err) }

// Register 注册 4 个工具（描述=tools.py docstring 原文：首行 + 换行 + 8 空格缩进的 Args 行）。
func Register(r *serverkit.Registrar) {
	hostDesc := "target hostname (localhost for local, others use SSH)"
	invDesc := func(line1 string) string { return line1 + "\n        Args: host - " + hostDesc }
	r.Add(mcp.NewTool("get_hardware_inventory",
		serverkit.ReadOnly(),
		mcp.WithDescription(invDesc("Collect hardware inventory for OS upgrade assessment. Includes CPU arch, memory, disk layout, LVM, network adapters, USB devices, virtualization platform.")),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
	), func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(result.Marshal(struct {
				Error string `json:"error"`
			}{Error: err.Error()})), nil
		}
		inv, err := runSelected(host, hardwareCmds)
		if err != nil {
			return mcp.NewToolResultText(invError(err)), nil
		}
		return mcp.NewToolResultText(invResult(inv)), nil
	})

	r.Add(mcp.NewTool("get_system_inventory",
		serverkit.ReadOnly(),
		mcp.WithDescription(invDesc("Collect system inventory for OS upgrade assessment. Includes system type (server detection), OS version, nkvers (Build info), kernel, cmdline, boot mode, enabled services, packages, kernel modules, sysctl, crontab, sshd config, environment, activation status, glibc version, yum repo config, grub default config, root partition free space, root/sudo availability.")),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
	), func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(result.Marshal(struct {
				Error string `json:"error"`
			}{Error: err.Error()})), nil
		}
		inv, err := runSelected(host, systemCmds)
		if err != nil {
			return mcp.NewToolResultText(invError(err)), nil
		}
		return mcp.NewToolResultText(invResult(deriveSystemType(inv))), nil
	})

	r.Add(mcp.NewTool("get_network_inventory",
		serverkit.ReadOnly(),
		mcp.WithDescription(invDesc("Collect network inventory for OS upgrade assessment. Includes firewall status (iptables/firewalld/netfilter modules) that may affect repo access or post-upgrade connectivity.")),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
	), func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(result.Marshal(struct {
				Error string `json:"error"`
			}{Error: err.Error()})), nil
		}
		inv, err := runSelected(host, networkCmds)
		if err != nil {
			return mcp.NewToolResultText(invError(err)), nil
		}
		return mcp.NewToolResultText(invResult(inv)), nil
	})

	r.Add(mcp.NewTool("get_security_inventory",
		serverkit.ReadOnly(),
		mcp.WithDescription(invDesc("Collect security and compliance inventory for OS upgrade assessment. Includes Kylin security mode (security-switch), SELinux/AppArmor, audit, auth, disk encryption, third-party security software.")),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
	), func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(result.Marshal(struct {
				Error string `json:"error"`
			}{Error: err.Error()})), nil
		}
		inv, err := runSelected(host, securityCmds)
		if err != nil {
			return mcp.NewToolResultText(invError(err)), nil
		}
		return mcp.NewToolResultText(invResult(inv)), nil
	})
}
