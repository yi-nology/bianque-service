from common import _detect_system_type, check_host, ssh_exec_batch, SSHError


_HARDWARE_CMDS = [
    ("cpu", "lscpu 2>/dev/null || cat /proc/cpuinfo | head -30"),
    ("memory", "free -h; echo '==='; cat /proc/meminfo | head -10"),
    ("disk", "lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINT 2>/dev/null; echo '==='; df -h"),
    ("lvm", "ls /dev/mapper/ 2>/dev/null; echo '==='; cat /proc/mounts 2>/dev/null | grep -i mapper"),
    ("network_adapters", "lspci -nn 2>/dev/null | grep -i ether; echo '==='; ip -br link 2>/dev/null || ip link show"),
    ("usb_devices", "lsusb 2>/dev/null || echo 'no lsusb'"),
    ("virtualization", "systemd-detect-virt 2>/dev/null || echo 'unknown'; echo '==='; cat /sys/class/dmi/id/product_name 2>/dev/null || echo 'no dmi'; echo '==='; cat /sys/class/dmi/id/sys_vendor 2>/dev/null"),
]

_SYSTEM_CMDS = [
    ("os_version", "cat /etc/kylin-release 2>/dev/null || cat /etc/os-release 2>/dev/null"),
    ("kernel", "uname -a"),
    ("cmdline", "cat /proc/cmdline 2>/dev/null"),
    ("boot_mode", "ls /sys/firmware/efi >/dev/null 2>&1 && echo 'UEFI' || echo 'BIOS'; mokutil --sb-state 2>/dev/null || echo 'no mokutil'"),
    ("enabled_services", "systemctl list-unit-files --state=enabled --type=service 2>/dev/null | head -50"),
    ("package_count", "rpm -qa 2>/dev/null | wc -l"),
    ("kernel_modules", "lsmod 2>/dev/null"),
    ("kernel_parameters", "sysctl -a 2>/dev/null | head -100"),
    ("key_packages", "rpm -q kernel kylin-release glibc openssl systemd kyupgrade kylin-pkgchecker extuner 2>/dev/null"),
    ("environment", "cat /etc/environment 2>/dev/null; echo '==='; cat /etc/profile.d/*.sh 2>/dev/null | head -50"),
    ("sshd_config", "grep -v '^#' /etc/ssh/sshd_config 2>/dev/null | grep -v '^$'"),
    ("crontab", "crontab -l 2>/dev/null || echo 'no crontab'; echo '==='; systemctl list-timers --all 2>/dev/null | head -20"),
    ("activation", "ls -la /etc/.kyhwid 2>/dev/null && echo 'kyhwid exists' || echo 'no kyhwid'; echo '==='; kylin-system-verify 2>/dev/null || echo 'no kylin-system-verify'"),
    ("glibc_version", "ldd --version 2>/dev/null | head -1; echo '==='; ldconfig -p 2>/dev/null | wc -l"),
    ("nkvers", "nkvers 2>/dev/null || echo 'no nkvers'"),
    ("yum_repos", "cat /etc/yum.repos.d/*.repo 2>/dev/null || echo 'no repo files'"),
    ("grub_config", "cat /etc/default/grub 2>/dev/null || echo 'no /etc/default/grub'"),
    ("disk_free_mb", "df -m / 2>/dev/null | tail -1 | awk '{print $4}'"),
    ("root_sudo", "id -u; echo '==='; command -v sudo >/dev/null 2>&1 && echo yes || echo no"),
]

_NETWORK_CMDS = [
    ("firewall", "cat /proc/net/ip_tables_names 2>/dev/null || echo 'no iptables'; echo '==='; systemctl is-active firewalld 2>/dev/null && firewall-cmd --state 2>/dev/null || echo 'no firewalld'; echo '==='; lsmod 2>/dev/null | grep -E 'iptable|nf_tables|ip6table' || echo 'no netfilter modules'"),
]

_SECURITY_CMDS = [
    ("security_switch", "security-switch --get 2>/dev/null || echo 'no security-switch'"),
    ("selinux", "getenforce 2>/dev/null || echo 'no selinux'; sestatus 2>/dev/null"),
    ("apparmor", "cat /sys/module/apparmor/parameters/enabled 2>/dev/null; echo '==='; ls /sys/kernel/security/apparmor/ 2>/dev/null || echo 'no apparmor securityfs'"),
    ("audit", "systemctl is-active auditd 2>/dev/null; echo '==='; systemctl is-enabled auditd 2>/dev/null"),
    ("auth", "cat /etc/pam.d/system-auth 2>/dev/null || cat /etc/pam.d/common-auth 2>/dev/null; echo '==='; cat /etc/nsswitch.conf 2>/dev/null | grep passwd"),
    ("disk_encryption", "lsblk -o NAME,FSTYPE 2>/dev/null | grep -i crypto || echo 'no crypto partition'; echo '==='; ls /dev/mapper/ 2>/dev/null | grep -i luks || echo 'no luks mapper'"),
    ("third_party_security", "systemctl list-units --type=service --state=running 2>/dev/null | grep -iE 'edr|hids|ids|clam|sophos|kaspersky|symantec|trend|360|huorong|sangfor|topsec|venustech|iie|antivirus' || echo 'no third-party security software detected'"),
]


def register(mcp):
    @mcp.tool()
    def get_hardware_inventory(host: str) -> dict:
        """Collect hardware inventory for OS upgrade assessment. Includes CPU arch, memory, disk layout, LVM, network adapters, USB devices, virtualization platform.
        Args: host - target hostname (localhost for local, others use SSH)"""
        err = check_host(host)
        if err:
            return {"error": err}
        keys, cmds = zip(*_HARDWARE_CMDS)
        try:
            outs = ssh_exec_batch(host, list(cmds), 30)
        except SSHError as e:
            return {"error": str(e)}
        return dict(zip(keys, outs))

    @mcp.tool()
    def get_system_inventory(host: str) -> dict:
        """Collect system inventory for OS upgrade assessment. Includes system type (server detection), OS version, nkvers (Build info), kernel, cmdline, boot mode, enabled services, packages, kernel modules, sysctl, crontab, sshd config, environment, activation status, glibc version, yum repo config, grub default config, root partition free space, root/sudo availability.
        Args: host - target hostname (localhost for local, others use SSH)"""
        err = check_host(host)
        if err:
            return {"error": err}
        keys, cmds = zip(*_SYSTEM_CMDS)
        try:
            outs = ssh_exec_batch(host, list(cmds), 30)
        except SSHError as e:
            return {"error": str(e)}
        inv = dict(zip(keys, outs))
        return {"system_type": _detect_system_type(inv["os_version"]), **inv}

    @mcp.tool()
    def get_network_inventory(host: str) -> dict:
        """Collect network inventory for OS upgrade assessment. Includes firewall status (iptables/firewalld/netfilter modules) that may affect repo access or post-upgrade connectivity.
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
    def get_security_inventory(host: str) -> dict:
        """Collect security and compliance inventory for OS upgrade assessment. Includes Kylin security mode (security-switch), SELinux/AppArmor, audit, auth, disk encryption, third-party security software.
        Args: host - target hostname (localhost for local, others use SSH)"""
        err = check_host(host)
        if err:
            return {"error": err}
        keys, cmds = zip(*_SECURITY_CMDS)
        try:
            outs = ssh_exec_batch(host, list(cmds), 30)
        except SSHError as e:
            return {"error": str(e)}
        return dict(zip(keys, outs))
