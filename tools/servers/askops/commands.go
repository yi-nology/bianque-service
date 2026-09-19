// 命令表：ask-ops inventory/perf/ports 工具的采集命令与 section 映射——逐字复制自
// ask-ops/tools.py:100-198（_HARDWARE/_SYSTEM/_NETWORK/_SECURITY/_PERF/_PORT 六组）。
//
// 逐字守卫：TestCommandTablesVerbatimFromPython 以 ask-ops/tools.py 源码原文做
// substring tripwire，防止移植手误漂移。表为有序切片（Python list of tuples），
// 顺序即批处理命令顺序，不可重排。
package askops

// cmdEntry 单条采集命令 (key, cmd)：Python _select/_run_selected 的元组等价物。
type cmdEntry struct {
	Key string
	Cmd string
}

var hardwareSections = map[string][]string{
	"cpu":     {"cpu"},
	"memory":  {"memory"},
	"disk":    {"disk", "lvm"},
	"network": {"network_adapters"},
	"usb":     {"usb_devices"},
	"virt":    {"virtualization"},
}

// hardwareOptIn 冷门字段：默认 "all" 不采集，仅按对应 section 显式索取
// （Python _HARDWARE_OPT_IN）。
var hardwareOptIn = map[string]bool{"usb_devices": true}

var hardwareCmds = []cmdEntry{
	{"cpu", "lscpu 2>/dev/null || cat /proc/cpuinfo | head -30"},
	{"memory", "free -h; echo '==='; cat /proc/meminfo | head -10"},
	{"disk", "lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINT 2>/dev/null; echo '==='; df -h"},
	{"lvm", "ls /dev/mapper/ 2>/dev/null; echo '==='; cat /proc/mounts 2>/dev/null | grep -i mapper"},
	{"network_adapters", "ip -br link 2>/dev/null || ip link show; echo '==='; lspci -nn 2>/dev/null | grep -i ether || echo 'no pci nic info'"},
	{"usb_devices", "command -v lsusb >/dev/null 2>&1 && lsusb || echo 'no lsusb'"},
	{"virtualization", "systemd-detect-virt 2>/dev/null || echo 'unknown'; echo '==='; cat /sys/class/dmi/id/product_name 2>/dev/null || echo 'no dmi'; echo '==='; cat /sys/class/dmi/id/sys_vendor 2>/dev/null"},
}

var systemSections = map[string][]string{
	"os":         {"os_version", "os_release", "platform", "kernel", "cmdline", "boot_mode", "nkvers", "glibc_version"},
	"services":   {"enabled_services", "crontab"},
	"packages":   {"package_count", "key_packages", "yum_repos"},
	"kernel":     {"kernel_modules", "kernel_parameters"},
	"config":     {"environment", "sshd_config", "grub_config"},
	"disk":       {"root_disk", "root_sudo"},
	"activation": {"activation"},
}

// systemOptIn 冗长/冷门字段：默认 "all" 不采集（lsmod/sysctl 输出长且少用），仅
// section="kernel" 显式索取（Python _SYSTEM_OPT_IN）。注：os section 列出的
// "platform" 在命令表中无对应条目（Python 同——该键来自结果后处理派生，见
// systemDerived），section 过滤时天然不命中。
var systemOptIn = map[string]bool{"kernel_modules": true, "kernel_parameters": true}

var systemCmds = []cmdEntry{
	{"os_version", "cat /etc/kylin-release 2>/dev/null || cat /etc/os-release 2>/dev/null"},
	{"os_release", "cat /etc/os-release 2>/dev/null || cat /usr/lib/os-release 2>/dev/null"},
	{"kernel", "uname -a"},
	{"cmdline", "cat /proc/cmdline 2>/dev/null"},
	{"boot_mode", "ls /sys/firmware/efi >/dev/null 2>&1 && echo 'UEFI' || echo 'BIOS'; mokutil --sb-state 2>/dev/null || echo 'no mokutil'"},
	{"enabled_services", "systemctl list-unit-files --state=enabled --type=service 2>/dev/null | head -50"},
	{"package_count", "printf 'rpm: '; rpm -qa 2>/dev/null | wc -l; printf 'deb: '; dpkg -l 2>/dev/null | grep '^ii' | wc -l"},
	{"kernel_modules", "lsmod 2>/dev/null"},
	{"kernel_parameters", "sysctl -a 2>/dev/null | head -100"},
	{"key_packages", "rpm -q kernel kylin-release glibc openssl systemd extuner 2>/dev/null; echo '==='; dpkg-query -W -f='${Package} ${Version}\n' linux-image-generic linux-image openssh-server systemd libc6 dbus sudo 2>/dev/null | head -10"},
	{"environment", "cat /etc/environment 2>/dev/null; echo '==='; cat /etc/profile.d/*.sh 2>/dev/null | head -50"},
	{"sshd_config", "grep -v '^#' /etc/ssh/sshd_config 2>/dev/null | grep -v '^$'"},
	{"crontab", "crontab -l 2>/dev/null || echo 'no crontab'; echo '==='; systemctl list-timers --all 2>/dev/null | head -20"},
	{"activation", "if [ -f /etc/kylin-release ] || grep -qi kylin /etc/os-release 2>/dev/null; then ls -la /etc/.kyhwid 2>/dev/null && echo 'kyhwid exists' || echo 'no kyhwid'; echo '==='; kylin-system-verify 2>/dev/null || echo 'no kylin-system-verify'; else echo 'non-kylin platform: activation check not applicable'; fi"},
	{"glibc_version", "ldd --version 2>/dev/null | head -1; echo '==='; ldconfig -p 2>/dev/null | wc -l"},
	{"nkvers", "nkvers 2>/dev/null || echo 'no nkvers'"},
	{"yum_repos", "echo '[yum]'; cat /etc/yum.repos.d/*.repo 2>/dev/null; echo '[apt]'; cat /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources 2>/dev/null"},
	{"grub_config", "cat /etc/default/grub 2>/dev/null || echo 'no /etc/default/grub'"},
	{"root_disk", "df -h / 2>/dev/null | tail -1"},
	{"root_sudo", "id -u; echo '==='; command -v sudo >/dev/null 2>&1 && echo yes || echo no"},
}

var networkCmds = []cmdEntry{
	{"firewall", "cat /proc/net/ip_tables_names 2>/dev/null || echo 'no iptables'; echo '==='; systemctl is-active firewalld 2>/dev/null && firewall-cmd --state 2>/dev/null || echo 'no firewalld'; echo '==='; lsmod 2>/dev/null | grep -E 'iptable|nf_tables|ip6table' || echo 'no netfilter modules'; echo '==='; command -v ufw >/dev/null 2>&1 && ufw status verbose 2>/dev/null || echo 'no ufw'"},
}

var securitySections = map[string][]string{
	"mode":       {"security_switch", "selinux", "apparmor"},
	"audit":      {"audit"},
	"auth":       {"auth"},
	"crypto":     {"disk_encryption"},
	"thirdparty": {"third_party_security"},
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

var perfSections = map[string][]string{
	"load": {"loadavg"},
	"mem":  {"mem_summary", "top_mem_procs"},
	"cpu":  {"top_cpu_procs"},
	"io":   {"io_stat"},
}

var perfCmds = []cmdEntry{
	{"loadavg", "cat /proc/loadavg; echo '==='; uptime"},
	{"mem_summary", "free -h; echo '==='; cat /proc/meminfo | head -5"},
	{"top_cpu_procs", "ps -eo pid,ppid,user,%cpu,%mem,cmd --sort=-%cpu 2>/dev/null | head -11"},
	{"top_mem_procs", "ps -eo pid,ppid,user,%cpu,%mem,rss,cmd --sort=-%mem 2>/dev/null | head -11"},
	{"io_stat", "command -v iostat >/dev/null 2>&1 && iostat -x 1 2 2>/dev/null | tail -15 || echo 'no iostat'"},
}

var portCmds = []cmdEntry{
	{"tcp_listening", "ss -tlnp 2>/dev/null || netstat -tlnp 2>/dev/null || echo 'no ss/netstat'"},
	{"udp_listening", "ss -ulnp 2>/dev/null || netstat -ulnp 2>/dev/null || echo 'no ss/netstat'"},
}
