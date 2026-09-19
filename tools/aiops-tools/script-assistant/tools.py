import os
import shlex

from common import SSHError, check_host, ssh_exec_batch

READ_FILE_CAP = 10 * 1024 * 1024  # 10MB per file
# read_files 仅允许读取脚本/配置文件类文本，防止任意文件（凭证等）外泄
READ_FILE_ALLOWED_EXTS = (
    ".py", ".sh", ".bash", ".zsh", ".yml", ".yaml", ".toml", ".conf", ".cfg",
    ".ini", ".json", ".xml", ".md", ".txt", ".log", ".service", ".rules",
    ".list", ".sources", ".cnf", ".profile", ".bashrc",
)
READ_FILE_DENIED_PARTS = (
    "/.ssh/", "id_rsa", "id_ed25519", "id_dsa", "id_ecdsa", ".aws/", ".kube/",
    ".docker/", "/etc/ssh/", "/etc/shadow", "/etc/gshadow", "/etc/passwd",
    "/etc/sudoers", "/.gnupg/", ".netrc", ".pgpass",
    "credential", "credentials", "secret", "private_key", ".pem", ".key",
)


def _validate_read_path(p) -> str | None:
    """校验 read_files 的单个路径。返回 None 允许；非空字符串为拒绝原因。

    规则：命中敏感凭证路径（SSH 私钥、/etc/shadow、云凭证等）一律拒绝；
    其余路径若带扩展名则须在允许列表（脚本/配置文件）内，无扩展名的
    普通文本文件（如 /etc/hosts、临时文件）允许读取。"""
    if not isinstance(p, str) or not p.strip():
        return "路径为空"
    p = p.strip()
    low = p.lower()
    for part in READ_FILE_DENIED_PARTS:
        if part in low:
            return f"路径 {p} 为敏感文件，已拒绝读取"
    ext = os.path.splitext(p)[1].lower()
    if ext and ext not in READ_FILE_ALLOWED_EXTS:
        return f"路径 {p} 扩展名 {ext} 不在允许列表（脚本/配置文件）内"
    return None


def _read_file_cmd(quoted_path: str) -> str:
    """Shell command: emit error marker, or size header + capped body.
    ``quoted_path`` must already be shlex.quote()-d by the caller.
    Error branches must NOT exit the shell: remote batches concatenate several
    of these into one script, and an exit would abort every later file."""
    return (
        f"f={quoted_path}\n"
        "if [ ! -e \"$f\" ]; then printf 'KYAIOPS_FILE_ERROR:no such file\\n'\n"
        "elif [ ! -f \"$f\" ] || [ -d \"$f\" ]; then printf 'KYAIOPS_FILE_ERROR:not a regular file\\n'\n"
        "elif [ ! -r \"$f\" ]; then printf 'KYAIOPS_FILE_ERROR:permission denied\\n'\n"
        "else\n"
        "  sz=$(stat -c %s \"$f\" 2>/dev/null || stat -f %z \"$f\" 2>/dev/null || echo 0)\n"
        "  printf 'KYAIOPS_SIZE:%s\\n' \"$sz\"\n"
        "  head -c 10485760 \"$f\"\n"
        "fi"
    )


def _parse_file_out(path: str, out: str) -> dict:
    """Parse one file command's stdout into a result dict."""
    if not out:
        return {"path": path, "error": "unexpected output"}
    first, _, rest = out.partition("\n")
    if first.startswith("KYAIOPS_FILE_ERROR:"):
        reason = first[len("KYAIOPS_FILE_ERROR:"):].strip()
        return {"path": path, "error": f"{path}: {reason}"}
    if first.startswith("KYAIOPS_SIZE:"):
        try:
            n = int(first[len("KYAIOPS_SIZE:"):].strip())
        except ValueError:
            return {"path": path, "error": "unexpected output"}
        return {
            "path": path,
            "size": n,
            "truncated": n > READ_FILE_CAP,
            "content": rest,
        }
    return {"path": path, "error": "unexpected output"}


def register(mcp):
    @mcp.tool()
    def get_system_env(host: str) -> dict:
        """Collect comprehensive target-host facts for script generation in a single SSH round-trip (or local subprocess batch). Read-only.
        Covers: OS release, kernel, arch, hostname, package manager (dnf/yum), SELinux mode,
        disk layout (lsblk) + usage (df), network interfaces + routes, firewall backend + current rules,
        running services, memory, cron jobs, container runtime + instances.
        Args: host - target hostname (localhost for local, others use SSH)"""
        err = check_host(host)
        if err:
            return {"error": err}
        cmds = [
            ("os_release", "cat /etc/kylin-release 2>/dev/null || head -3 /etc/os-release 2>/dev/null"),
            ("kernel", "uname -r"),
            ("arch", "uname -m"),
            ("hostname", "hostname"),
            ("pm_detect", "command -v dnf >/dev/null 2>&1 && echo dnf; command -v yum >/dev/null 2>&1 && echo yum"),
            ("selinux_mode", "getenforce 2>/dev/null || echo disabled"),
            ("block_devices", "lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINT 2>/dev/null"),
            ("disk_usage", "df -h 2>/dev/null"),
            ("net_ifaces", "ip -o addr show 2>/dev/null"),
            ("net_routes", "ip route 2>/dev/null"),
            ("fw_backend", "systemctl is-active firewalld 2>/dev/null && echo firewalld; command -v iptables >/dev/null 2>&1 && echo iptables; command -v nft >/dev/null 2>&1 && echo nftables"),
            ("fw_state", "firewall-cmd --get-default-zone 2>/dev/null; firewall-cmd --list-all 2>/dev/null; iptables -L -n 2>/dev/null | head -30; nft list ruleset 2>/dev/null | head -30"),
            ("running_services", "systemctl list-units --type=service --state=running --no-pager --plain 2>/dev/null | head -50"),
            ("memory", "free -h 2>/dev/null"),
            ("cron_jobs", "crontab -l 2>/dev/null; echo '--- /etc/cron.d/ ---'; ls /etc/cron.d/ 2>/dev/null"),
            ("container_runtime", "command -v docker >/dev/null 2>&1 && echo docker; command -v podman >/dev/null 2>&1 && echo podman; command -v nerdctl >/dev/null 2>&1 && echo nerdctl"),
            ("containers", "command -v docker >/dev/null 2>&1 && docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' 2>/dev/null; command -v podman >/dev/null 2>&1 && podman ps -a --format '{{.Names}} {{.Image}} {{.Status}}' 2>/dev/null"),
        ]
        keys, cmd_list = zip(*cmds)
        try:
            outs = ssh_exec_batch(host, list(cmd_list), 30)
        except SSHError as e:
            return {"error": str(e)}
        d = dict(zip(keys, outs))

        mgr = "unknown"
        for line in d["pm_detect"].strip().splitlines():
            s = line.strip()
            if s in ("dnf", "yum"):
                mgr = s
                break

        backend = "unknown"
        for line in d["fw_backend"].strip().splitlines():
            s = line.strip()
            if s in ("firewalld", "iptables", "nftables"):
                backend = s
                break

        runtime = "none"
        for line in d["container_runtime"].strip().splitlines():
            s = line.strip()
            if s in ("docker", "podman", "nerdctl"):
                runtime = s
                break

        return {
            "os": {
                "release": d["os_release"].strip(),
                "kernel": d["kernel"].strip(),
                "arch": d["arch"].strip(),
                "hostname": d["hostname"].strip(),
            },
            "package_manager": mgr,
            "selinux_mode": d["selinux_mode"].strip(),
            "disk": {
                "block_devices": d["block_devices"].strip(),
                "usage": d["disk_usage"].strip(),
            },
            "network": {
                "interfaces": d["net_ifaces"].strip(),
                "routes": d["net_routes"].strip(),
                "firewall_backend": backend,
                "firewall_state": d["fw_state"].strip(),
            },
            "services": {
                "running": d["running_services"].strip(),
            },
            "memory": d["memory"].strip(),
            "cron": d["cron_jobs"].strip(),
            "containers": {
                "runtime": runtime,
                "instances": d["containers"].strip(),
            },
        }

    @mcp.tool()
    def read_files(host: str, paths: list) -> dict:
        """Read text content of multiple files on the target host in one SSH round-trip.
        Each path is read independently; a missing/unreadable file yields a per-file
        {"error": ...} entry, others still succeed. host uses the same local-subprocess/SSH
        dispatch as get_system_env. Files are capped to 10MB each (truncated=true if larger).
        Args:
          host - target hostname (localhost for local, others use SSH)
          paths - list of file paths to read on the target host"""
        err = check_host(host)
        if err:
            return {"error": err}
        if not paths or not isinstance(paths, list):
            return {"error": "paths 为空"}
        # 逐路径校验：不合法/敏感路径按 per-file error 返回，其余照常读取
        cmds = []
        idx_map = []
        results = [None] * len(paths)
        for i, p in enumerate(paths):
            reason = _validate_read_path(p)
            if reason is not None:
                results[i] = {"path": str(p), "error": reason}
                continue
            cmds.append(_read_file_cmd(shlex.quote(p.strip())))
            idx_map.append(i)
        if cmds:
            try:
                outs = ssh_exec_batch(host, cmds, 30)
            except SSHError as e:
                return {"error": str(e)}
            for j, i in enumerate(idx_map):
                results[i] = _parse_file_out(paths[i].strip(), outs[j] if j < len(outs) else "")
        return {"files": [r for r in results if r is not None]}
