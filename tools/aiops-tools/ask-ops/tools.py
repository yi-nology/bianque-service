import re
import shlex

from common import (
    SSHError,
    _detect_system_type,
    check_host,
    is_local,
    probe_host as probe_tcp_host,  # 别名：register 内同名工具会 shadow 模块级名，闭包内直呼将自递归
    ssh_exec_batch,
    validate_host,
)

_VALID_LOG_LEVELS = {"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}
_SORT_SPEC = {"cpu": "-%cpu", "mem": "-%mem", "rss": "-rss", "pid": "-pid", "start": "-start"}
_UNIT_RE = re.compile(r"^[a-zA-Z0-9.@_-]+$")

# 已知发行版 ID → 包族（os-release 的 ID 统一小写后匹配）；族兜底走 ID_LIKE 子串。
_RPM_IDS = {"centos", "rhel", "kylin", "openeuler", "anolis", "anolisos", "rocky", "almalinux",
            "fedora", "ol", "euleros", "suse", "opensuse", "fusionos", "cos"}
_DEBIAN_IDS = {"ubuntu", "debian", "uos", "deepin", "openkylin"}
_FAMILY_LIKE_HINTS = ("rhel", "fedora", "suse", "centos", "debian")


def _parse_platform(text):
    """/etc/os-release（KEY=VALUE）→ 结构化平台画像（多发行版支持：bianque 平台适配矩阵的机器可读源）。

    返回 dict（distro_id/id_like/pretty_name/version/variant/family），family ∈ rpm|debian|unknown
    ——未知发行版按 ID_LIKE 兜底判族，供按族选包管理/防火墙命令。输入为空或解析不出任何字段返回 None。"""
    fields = {}
    for line in (text or "").splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, _, v = line.partition("=")
        k, v = k.strip(), v.strip().strip('"').strip("'")
        if k in ("ID", "ID_LIKE", "PRETTY_NAME", "VERSION_ID", "VARIANT"):
            fields[k] = v
    if not fields:
        return None
    distro_id = fields.get("ID", "").lower()
    id_like = fields.get("ID_LIKE", "")
    id_like_l = id_like.lower()
    if distro_id in _DEBIAN_IDS or "debian" in id_like_l:
        family = "debian"
    elif distro_id in _RPM_IDS or any(h in id_like_l for h in _FAMILY_LIKE_HINTS):
        family = "rpm"
    else:
        family = "unknown"
    return {
        "distro_id": distro_id,
        "id_like": id_like,
        "pretty_name": fields.get("PRETTY_NAME", ""),
        "version": fields.get("VERSION_ID", ""),
        "variant": fields.get("VARIANT", ""),
        "family": family,
    }


def _safe_unit(service: str) -> str:
    """Validate systemd unit name; reject anything with shell metacharacters."""
    s = (service or "").strip()
    if not s:
        return ""
    if not _UNIT_RE.match(s):
        raise ValueError(f"invalid service name (rejected to prevent injection): {service!r}")
    return s


def _select(cmds, sections, section, opt_in=None):
    """返回指定 section 的 (key,cmd) 子集；section 空/None/'all' 返回全量（排除 opt_in 标记的冷门项）。
    指定具体 section 时，opt_in 项若属于该 section 仍返回（按需索取）。
    返回 None 表示 section 非法（调用方据此返回 error）。"""
    opt_in = opt_in or set()
    if not section or section.strip().lower() == "all":
        return [(k, c) for k, c in cmds if k not in opt_in]
    s = section.strip().lower()
    if s not in sections:
        return None
    wanted = set(sections[s])
    return [(k, c) for k, c in cmds if k in wanted]


def _run_selected(host, sel):
    """Run a _select result [(key, cmd), ...] on host. Returns dict or {"error": ...}.

    Guards empty/None sel (zip(*[]) would crash with ValueError) and SSHError.
    Latent with current section maps, but a future empty mapping must not take
    the agent down with a traceback."""
    if not sel:
        return {"error": "no commands matched"}
    keys, cmds = zip(*sel)
    try:
        outs = ssh_exec_batch(host, list(cmds), 30)
    except SSHError as e:
        return {"error": str(e)}
    return dict(zip(keys, outs))


_HARDWARE_SECTIONS = {
    "cpu": ["cpu"],
    "memory": ["memory"],
    "disk": ["disk", "lvm"],
    "network": ["network_adapters"],
    "usb": ["usb_devices"],
    "virt": ["virtualization"],
}

# 冷门字段：默认 "all" 不采集，仅按对应 section 显式索取
_HARDWARE_OPT_IN = {"usb_devices"}

_HARDWARE_CMDS = [
    ("cpu", "lscpu 2>/dev/null || cat /proc/cpuinfo | head -30"),
    ("memory", "free -h; echo '==='; cat /proc/meminfo | head -10"),
    ("disk", "lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINT 2>/dev/null; echo '==='; df -h"),
    ("lvm", "ls /dev/mapper/ 2>/dev/null; echo '==='; cat /proc/mounts 2>/dev/null | grep -i mapper"),
    ("network_adapters", "ip -br link 2>/dev/null || ip link show; echo '==='; lspci -nn 2>/dev/null | grep -i ether || echo 'no pci nic info'"),
    ("usb_devices", "command -v lsusb >/dev/null 2>&1 && lsusb || echo 'no lsusb'"),
    ("virtualization", "systemd-detect-virt 2>/dev/null || echo 'unknown'; echo '==='; cat /sys/class/dmi/id/product_name 2>/dev/null || echo 'no dmi'; echo '==='; cat /sys/class/dmi/id/sys_vendor 2>/dev/null"),
]

_SYSTEM_SECTIONS = {
    "os": ["os_version", "os_release", "platform", "kernel", "cmdline", "boot_mode", "nkvers", "glibc_version"],
    "services": ["enabled_services", "crontab"],
    "packages": ["package_count", "key_packages", "yum_repos"],
    "kernel": ["kernel_modules", "kernel_parameters"],
    "config": ["environment", "sshd_config", "grub_config"],
    "disk": ["root_disk", "root_sudo"],
    "activation": ["activation"],
}

# 冗长/冷门字段：默认 "all" 不采集（lsmod/sysctl 输出长且少用），仅 section="kernel" 显式索取
_SYSTEM_OPT_IN = {"kernel_modules", "kernel_parameters"}

_SYSTEM_CMDS = [
    ("os_version", "cat /etc/kylin-release 2>/dev/null || cat /etc/os-release 2>/dev/null"),
    ("os_release", "cat /etc/os-release 2>/dev/null || cat /usr/lib/os-release 2>/dev/null"),
    ("kernel", "uname -a"),
    ("cmdline", "cat /proc/cmdline 2>/dev/null"),
    ("boot_mode", "ls /sys/firmware/efi >/dev/null 2>&1 && echo 'UEFI' || echo 'BIOS'; mokutil --sb-state 2>/dev/null || echo 'no mokutil'"),
    ("enabled_services", "systemctl list-unit-files --state=enabled --type=service 2>/dev/null | head -50"),
    ("package_count", "printf 'rpm: '; rpm -qa 2>/dev/null | wc -l; printf 'deb: '; dpkg -l 2>/dev/null | grep '^ii' | wc -l"),
    ("kernel_modules", "lsmod 2>/dev/null"),
    ("kernel_parameters", "sysctl -a 2>/dev/null | head -100"),
    ("key_packages", "rpm -q kernel kylin-release glibc openssl systemd extuner 2>/dev/null; echo '==='; dpkg-query -W -f='${Package} ${Version}\n' linux-image-generic linux-image openssh-server systemd libc6 dbus sudo 2>/dev/null | head -10"),
    ("environment", "cat /etc/environment 2>/dev/null; echo '==='; cat /etc/profile.d/*.sh 2>/dev/null | head -50"),
    ("sshd_config", "grep -v '^#' /etc/ssh/sshd_config 2>/dev/null | grep -v '^$'"),
    ("crontab", "crontab -l 2>/dev/null || echo 'no crontab'; echo '==='; systemctl list-timers --all 2>/dev/null | head -20"),
    ("activation", "if [ -f /etc/kylin-release ] || grep -qi kylin /etc/os-release 2>/dev/null; then ls -la /etc/.kyhwid 2>/dev/null && echo 'kyhwid exists' || echo 'no kyhwid'; echo '==='; kylin-system-verify 2>/dev/null || echo 'no kylin-system-verify'; else echo 'non-kylin platform: activation check not applicable'; fi"),
    ("glibc_version", "ldd --version 2>/dev/null | head -1; echo '==='; ldconfig -p 2>/dev/null | wc -l"),
    ("nkvers", "nkvers 2>/dev/null || echo 'no nkvers'"),
    ("yum_repos", "echo '[yum]'; cat /etc/yum.repos.d/*.repo 2>/dev/null; echo '[apt]'; cat /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources 2>/dev/null"),
    ("grub_config", "cat /etc/default/grub 2>/dev/null || echo 'no /etc/default/grub'"),
    ("root_disk", "df -h / 2>/dev/null | tail -1"),
    ("root_sudo", "id -u; echo '==='; command -v sudo >/dev/null 2>&1 && echo yes || echo no"),
]

_NETWORK_CMDS = [
    ("firewall", "cat /proc/net/ip_tables_names 2>/dev/null || echo 'no iptables'; echo '==='; systemctl is-active firewalld 2>/dev/null && firewall-cmd --state 2>/dev/null || echo 'no firewalld'; echo '==='; lsmod 2>/dev/null | grep -E 'iptable|nf_tables|ip6table' || echo 'no netfilter modules'; echo '==='; command -v ufw >/dev/null 2>&1 && ufw status verbose 2>/dev/null || echo 'no ufw'"),
]

_SECURITY_SECTIONS = {
    "mode": ["security_switch", "selinux", "apparmor"],
    "audit": ["audit"],
    "auth": ["auth"],
    "crypto": ["disk_encryption"],
    "thirdparty": ["third_party_security"],
}

_SECURITY_CMDS = [
    ("security_switch", "security-switch --get 2>/dev/null || echo 'no security-switch'"),
    ("selinux", "getenforce 2>/dev/null || echo 'no selinux'; sestatus 2>/dev/null"),
    ("apparmor", "cat /sys/module/apparmor/parameters/enabled 2>/dev/null; echo '==='; ls /sys/kernel/security/apparmor/ 2>/dev/null || echo 'no apparmor securityfs'"),
    ("audit", "systemctl is-active auditd 2>/dev/null; echo '==='; systemctl is-enabled auditd 2>/dev/null"),
    ("auth", "cat /etc/pam.d/system-auth 2>/dev/null || cat /etc/pam.d/common-auth 2>/dev/null; echo '==='; cat /etc/nsswitch.conf 2>/dev/null | grep passwd"),
    ("disk_encryption", "lsblk -o NAME,FSTYPE 2>/dev/null | grep -i crypto || echo 'no crypto partition'; echo '==='; ls /dev/mapper/ 2>/dev/null | grep -i luks || echo 'no luks mapper'"),
    ("third_party_security", "systemctl list-units --type=service --state=running 2>/dev/null | grep -iE 'edr|hids|ids|clam|sophos|kaspersky|symantec|trend|360|huorong|sangfor|topsec|venustech|iie|antivirus' || echo 'no third-party security software detected'"),
]

_PERF_SECTIONS = {
    "load": ["loadavg"],
    "mem": ["mem_summary", "top_mem_procs"],
    "cpu": ["top_cpu_procs"],
    "io": ["io_stat"],
}

_PERF_CMDS = [
    ("loadavg", "cat /proc/loadavg; echo '==='; uptime"),
    ("mem_summary", "free -h; echo '==='; cat /proc/meminfo | head -5"),
    ("top_cpu_procs", "ps -eo pid,ppid,user,%cpu,%mem,cmd --sort=-%cpu 2>/dev/null | head -11"),
    ("top_mem_procs", "ps -eo pid,ppid,user,%cpu,%mem,rss,cmd --sort=-%mem 2>/dev/null | head -11"),
    ("io_stat", "command -v iostat >/dev/null 2>&1 && iostat -x 1 2 2>/dev/null | tail -15 || echo 'no iostat'"),
]

_PORT_CMDS = [
    ("tcp_listening", "ss -tlnp 2>/dev/null || netstat -tlnp 2>/dev/null || echo 'no ss/netstat'"),
    ("udp_listening", "ss -ulnp 2>/dev/null || netstat -ulnp 2>/dev/null || echo 'no ss/netstat'"),
]


def register(mcp):
    @mcp.tool()
    def get_hardware_inventory(host: str, section: str = "all") -> dict:
        """Collect hardware inventory. Includes CPU arch, memory, disk layout, LVM, network adapters, virtualization platform. USB devices are opt-in (section="usb"), excluded from default "all" (rarely needed in ops Q&A).
        Args:
          host - target hostname (localhost for local, others use SSH)
          section - subset to collect: cpu|memory|disk|network|usb|virt|all (default all; default excludes usb)."""
        err = check_host(host)
        if err:
            return {"error": err}
        sel = _select(_HARDWARE_CMDS, _HARDWARE_SECTIONS, section, _HARDWARE_OPT_IN)
        if sel is None:
            return {"error": f"invalid section {section!r}; valid: {sorted(_HARDWARE_SECTIONS)} or 'all'"}
        return _run_selected(host, sel)

    @mcp.tool()
    def get_system_inventory(host: str, section: str = "all") -> dict:
        """Collect system inventory. Includes system type (server/desktop), OS version, structured platform profile (os-release: distro_id/pretty_name/version/variant/family rpm|debian|unknown — use it to pick family-correct package manager/firewall commands), nkvers, kernel, cmdline, boot mode, enabled services, package count + key packages (both RPM and Debian families reported, labeled rpm:/deb:), crontab, sshd config, environment, activation (Kylin-only; N/A elsewhere), package sources ([yum]/[apt] sections), grub config, root disk, root/sudo. kernel modules (lsmod) and sysctl parameters are opt-in (section="kernel"), excluded from default "all" (verbose, rarely the focus).
        Args:
          host - target hostname (localhost for local, others use SSH)
          section - subset to collect: os|services|packages|kernel|config|disk|activation|all (default all; default excludes kernel modules/sysctl)."""
        err = check_host(host)
        if err:
            return {"error": err}
        sel = _select(_SYSTEM_CMDS, _SYSTEM_SECTIONS, section, _SYSTEM_OPT_IN)
        if sel is None:
            return {"error": f"invalid section {section!r}; valid: {sorted(_SYSTEM_SECTIONS)} or 'all'"}
        inv = _run_selected(host, sel)
        if "os_version" in inv:
            inv["system_type"] = _detect_system_type(inv["os_version"])
        if "os_release" in inv:
            platform = _parse_platform(inv["os_release"])
            if platform:
                inv["platform"] = platform
        return inv

    @mcp.tool()
    def get_network_inventory(host: str) -> dict:
        """Collect network inventory. Includes firewall status (iptables/firewalld/netfilter modules/ufw). For NIC interfaces/IP use get_hardware_inventory(section="network").
        Args: host - target hostname (localhost for local, others use SSH)"""
        err = check_host(host)
        if err:
            return {"error": err}
        keys, cmds = zip(*_NETWORK_CMDS)
        try:
            outs = ssh_exec_batch(host, list(cmds), 30)
        except SSHError as e:
            return {"error": str(e)}
        return dict(zip(keys, outs))

    @mcp.tool()
    def get_security_inventory(host: str, section: str = "all") -> dict:
        """Collect security and compliance inventory. Includes Kylin security mode (security-switch), SELinux/AppArmor, audit, auth, disk encryption, third-party security software.
        Args:
          host - target hostname (localhost for local, others use SSH)
          section - subset to collect: mode|audit|auth|crypto|thirdparty|all (default all)."""
        err = check_host(host)
        if err:
            return {"error": err}
        sel = _select(_SECURITY_CMDS, _SECURITY_SECTIONS, section)
        if sel is None:
            return {"error": f"invalid section {section!r}; valid: {sorted(_SECURITY_SECTIONS)} or 'all'"}
        return _run_selected(host, sel)

    @mcp.tool()
    def get_performance_snapshot(host: str, section: str = "all") -> dict:
        """Collect a real-time performance snapshot. Includes load average/uptime, memory usage, top-N processes by CPU and by memory, and iostat IO summary. For answering "why is it slow / is it under load" questions.
        Args:
          host - target hostname (localhost for local, others use SSH)
          section - subset to collect: load|mem|cpu|io|all (default all). Pass a focused section (e.g. section="mem" for a memory-pressure question) to skip unrelated commands and the ~2s iostat sample."""
        err = check_host(host)
        if err:
            return {"error": err}
        sel = _select(_PERF_CMDS, _PERF_SECTIONS, section)
        if sel is None:
            return {"error": f"invalid section {section!r}; valid: {sorted(_PERF_SECTIONS)} or 'all'"}
        return _run_selected(host, sel)

    @mcp.tool()
    def get_logs(
        host: str,
        service: str = "",
        level: str = "err",
        since: str = "1 hour ago",
    ) -> dict:
        """Collect filtered logs. Returns journalctl entries at the given priority level within a time window, plus dmesg error-level messages. If a service is given, also returns that unit's recent journal.
        Args:
          host - target hostname (localhost for local, others use SSH)
          service - optional systemd unit name (e.g. sshd.service); empty = system journal
          level - journalctl priority: emerg|alert|crit|err|warning|notice|info|debug (default err)
          since - journalctl --since time spec, e.g. "1 hour ago", "today", "2025-01-01" (default "1 hour ago")"""
        err = check_host(host)
        if err:
            return {"error": err}
        lvl = (level or "err").strip().lower()
        if lvl not in _VALID_LOG_LEVELS:
            return {"error": f"invalid level {level!r}; valid: {sorted(_VALID_LOG_LEVELS)}"}
        try:
            unit = _safe_unit(service)
        except ValueError as e:
            return {"error": str(e)}
        since_q = shlex.quote((since or "1 hour ago").strip())
        cmds = [
            ("journal_errors", f"command -v journalctl >/dev/null 2>&1 && journalctl -p {lvl} --since {since_q} --no-pager 2>/dev/null | tail -50 || echo 'no journalctl'"),
            ("dmesg_errors", "command -v dmesg >/dev/null 2>&1 && { dmesg --level=err,crit,alert,emerg 2>/dev/null || dmesg 2>/dev/null; } | tail -30 || echo 'no dmesg'"),
        ]
        if unit:
            cmds.append(("unit_journal", f"command -v journalctl >/dev/null 2>&1 && journalctl -u {unit} --no-pager 2>/dev/null | tail -50 || echo 'no journalctl'"))
        keys, c = zip(*cmds)
        try:
            outs = ssh_exec_batch(host, list(c), 30)
        except SSHError as e:
            return {"error": str(e)}
        return dict(zip(keys, outs))

    @mcp.tool()
    def get_processes(host: str, sort: str = "cpu", filter: str = "") -> dict:
        """List processes sorted by a field, optionally filtered by name. Returns top-20 process list and a per-user process count summary.
        Args:
          host - target hostname (localhost for local, others use SSH)
          sort - cpu|mem|rss|pid|start (default cpu)
          filter - optional substring to filter process cmd lines (e.g. "nginx", "java")"""
        err = check_host(host)
        if err:
            return {"error": err}
        s = (sort or "cpu").strip().lower()
        if s not in _SORT_SPEC:
            return {"error": f"invalid sort {sort!r}; valid: {sorted(_SORT_SPEC)}"}
        sort_flag = _SORT_SPEC[s]
        if filter and filter.strip():
            fq = shlex.quote(filter.strip())
            list_cmd = f"ps -eo pid,ppid,user,%cpu,%mem,rss,stat,start,cmd --sort={sort_flag} 2>/dev/null | grep -F -i {fq} | head -21"
        else:
            list_cmd = f"ps -eo pid,ppid,user,%cpu,%mem,rss,stat,start,cmd --sort={sort_flag} 2>/dev/null | head -21"
        cmds = [
            ("process_list", list_cmd),
            ("procs_by_user", "ps -eo user --no-headers 2>/dev/null | sort | uniq -c | sort -rn | head -10"),
        ]
        keys, c = zip(*cmds)
        try:
            outs = ssh_exec_batch(host, list(c), 30)
        except SSHError as e:
            return {"error": str(e)}
        return dict(zip(keys, outs))


    @mcp.tool()
    def probe_host(host: str) -> dict:
        """Probe target SSH reachability (preflight before opening a session; runs no commands and collects nothing).
        Distinguishes local execution (host resolves to THIS machine, collection will run via local subprocess)
        from remote SSH targets; for remote hosts reports format validity and TCP reachability
        (inherits ~/.ssh/config semantics: alias resolution, Port, ProxyJump).
        Args: host - target hostname / IP / ssh_config alias (localhost for local)"""
        h = (host or "").strip()
        if not h:
            return {"local": False, "reachable": False, "reason": "host 为空"}
        if is_local(h):
            return {"local": True, "reachable": True, "host": h}
        err = validate_host(h)
        if err:
            return {"local": False, "reachable": False, "reason": err, "host": h}
        reason = probe_tcp_host(h)
        out = {"local": False, "reachable": reason is None, "host": h}
        if reason is not None:
            out["reason"] = reason
        return out

    @mcp.tool()
    def get_listening_ports(host: str) -> dict:
        """List listening TCP and UDP ports with the owning process where available. For answering "what is listening / is port X open" questions.
        Args: host - target hostname (localhost for local, others use SSH)"""
        err = check_host(host)
        if err:
            return {"error": err}
        keys, cmds = zip(*_PORT_CMDS)
        try:
            outs = ssh_exec_batch(host, list(cmds), 30)
        except SSHError as e:
            return {"error": str(e)}
        return dict(zip(keys, outs))
