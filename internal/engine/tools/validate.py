#!/usr/bin/env python3
"""kyaiops script validator — shellcheck 主检（默认必装）+ 危险命令扫描 + verify/rollback set-e 硬门.

Usage: validate.py <script_path> <script_type>
Returns JSON to stdout: {status, errors, warnings, dangerous_commands}
"""
import json
import os
import re
import shutil
import subprocess
import sys

SCRIPT_DIR = "/tmp/kyaiops"

# rm 递归旗标（容忍旗标序/分写/长选项）：-rf / -fr / -r / -r -f / -f -r / --recursive [--force|-f]
_RM_RFLAG = (
    r"(?:"
    r"-[A-Za-z]*r[A-Za-z]*"
    r"|-[A-Za-z]*f[A-Za-z]*\s+-[A-Za-z]*r[A-Za-z]*"
    r"|-[A-Za-z]*r[A-Za-z]*\s+-[A-Za-z]*f[A-Za-z]*"
    r"|--recursive\b(?:\s+--force\b|\s+-f\b)?"
    r")"
)
# 关键系统目录（一级，rm -rf /etc 与 rm -rf / 同级灾难）
_RM_CRIT_DIR = r"(?:etc|usr|var|boot|bin|sbin|lib(?:64)?|opt|root|home|dev|proc|sys|run)\b"
# 关键包集（RPM/Debian 两族并集，对齐 internal/engine/executors/blacklist.go 多发行版补口）
_CRIT_PKGS = r"(?:openssh|kernel|linux-image|systemd|glibc|libc6|dbus|sudo)\b"

# 定位说明：逐行字面正则，仍属"建议性第二层防线"（server 端 safety 门 + 宿主黑名单为主门）。
# 已覆盖此前可绕过形态：旗标换序（-fr/--recursive）、引号包裹目标、关键子目录、
# 任意命令管道进 shell（curl|bash 只是特例）、base64 解码执行。
DANGEROUS_PATTERNS = [
    (rf"rm\s+{_RM_RFLAG}\s+[\"']?/(?:[\"']*(?:\s|$)|\*)", "rm -rf root path"),
    (rf"rm\s+{_RM_RFLAG}\s+[\"']?/{_RM_CRIT_DIR}", "rm -rf critical system dir"),
    (rf"rm\s+{_RM_RFLAG}\s+[\"']?(?:~|\$HOME)[\"']?(?:\s|$|/(?:\s|$|\*))", "rm -rf home path"),
    (r"dd\s+[^|;&]*of=/dev/(?:sd|nvme|vd|disk|mapper)", "dd to raw device"),
    (r"mkfs(?:\.\w+)?\s+/dev/", "format raw device"),
    (r"chmod\s+(?:-[A-Za-z]*R[A-Za-z]*\s+)?777\s+(?:-[A-Za-z]*R[A-Za-z]*\s+)?/[\"']?(?:\s|$|[*])", "chmod 777 root path"),
    (r"\|\s*(?:/\w+/)*(?:ba|z|da|k)?sh\b", "pipe to shell"),
    (r"kill\s+-9\s+-1\b", "kill all processes"),
    (r">{1,2}\s*/dev/(?:sd|nvme|vd|disk)", "redirect to raw device"),
    # 包灾难两族（RPM 系 yum/dnf/rpm -e；Debian 系 apt/apt-get/dpkg）与防火墙失防——
    # 卸载关键包不可远程恢复；清空/关闭防火墙使暴露面全开。
    (rf"(?:yum|dnf)\s+(?:remove|erase)\s[^#;\n]*{_CRIT_PKGS}", "remove critical system package (rpm)"),
    (rf"(?:apt|apt-get)\s+(?:[^#;\n]*\s)?(?:remove|purge)\s[^#;\n]*{_CRIT_PKGS}", "remove critical system package (deb)"),
    (rf"dpkg\s+(?:[^#;\n]*\s)?(?:-r|--remove|-P|--purge)\s[^#;\n]*{_CRIT_PKGS}", "remove critical system package (deb)"),
    (rf"rpm\s+(?:[^#;\n]*\s)?(?:-e|--erase)\s[^#;\n]*{_CRIT_PKGS}", "remove critical system package (rpm)"),
    (r"iptables\s+(?:[^#;\n]*\s)?(?:-F|--flush)(?:\s|$)|nft\s+flush\s+ruleset|ufw\s+(?:disable|reset)\b", "flush/disable firewall"),
]

FORK_BOMB_RE = re.compile(r":\s*\(\)\s*\{[\s\S]*?:\s*\|\s*:&")


def _check_path(path):
    # bianque 宿主进程自写临时文件调用（路径由工具自身生成）——env 开关跳过沙箱前缀检查。
    if os.environ.get("BQ_VALIDATE_ANY_PATH") == "1":
        return path
    real = os.path.realpath(path)
    if not real.startswith(SCRIPT_DIR + "/"):
        return None
    return real


# 一跳变量赋值（字面值；命令替换/反引号不追踪——静态分析边界，交由 server safety 门兜底）
_VAR_ASSIGN = re.compile(r'''^\s*(?:export\s+)?([A-Za-z_]\w*)=("|'|)(.*?)\2\s*$''')
_VAR_REF = re.compile(r"\$\{?([A-Za-z_]\w*)\}?")


def _expand_one_hop(line, variables):
    """把行内已赋值变量做一跳替换（值不再二次展开）——变量间接绕过（X=rm; $X -rf /）的
    静态对策：展开后的行同样过危险模式扫描。"""
    def sub(m):
        return variables.get(m.group(1), m.group(0))
    return _VAR_REF.sub(sub, line)


def _scan_dangerous(content):
    found = []
    # 一跳变量表：仅字面赋值（无命令替换/反引号）
    variables = {}
    for line in content.splitlines():
        m = _VAR_ASSIGN.match(line)
        if m and "$(" not in m.group(3) and "`" not in m.group(3):
            variables[m.group(1)] = m.group(3).strip().strip('"').strip("'")
    for i, line in enumerate(content.splitlines(), 1):
        # 三个变体：原行 / 去引号（r"m"、target 引号包裹）/ 一跳变量展开
        variants = {line, line.replace('"', "").replace("'", "")}
        expanded = _expand_one_hop(line, variables)
        if expanded != line:
            variants.add(expanded)
        hit = None
        for variant in variants:
            for pattern, label in DANGEROUS_PATTERNS:
                if re.search(pattern, variant):
                    hit = label
                    break
            if hit:
                break
        if hit:
            found.append({"line": i, "pattern": hit, "content": line.strip()})
    m = FORK_BOMB_RE.search(content)
    if m:
        line_no = content[:m.start()].count("\n") + 1
        snippet = m.group()
        if len(snippet) > 80:
            snippet = snippet[:77] + "..."
        found.append({"line": line_no, "pattern": "fork bomb", "content": snippet})
    return found


# verify/rollback 硬门：文件名以 verify/rollback 开头，禁用 set -e（预期失败不中断）。
# 精简版：只查行首独立 `set -e...` / `set -o errexit`；`set -E`（errtrace）不算 errexit。
# 字符串内/eval 内/行中 `&& set -e` 等极端场景可能漏报——简化取舍，shellcheck 亦不覆盖此业务规则。
_VERIFY_SET_E_RE = re.compile(r"^set\s+-(?:[a-zA-Z]*e|o\s+errexit\b)")


def _scan_verify_set_e_gate(content: str, filename: str = "") -> list:
    """verify/rollback 脚本禁用 set -e 的硬门（error 级）。

    命中返回 [{"severity": "error", "pattern": ..., "content": <行内容>}]，否则空列表。
    """
    if not os.path.basename(filename).startswith(("verify", "rollback")):
        return []
    for i, raw in enumerate(content.splitlines(), 1):
        s = raw.strip()
        if s.startswith("#") or not s:
            continue
        if _VERIFY_SET_E_RE.search(s):
            return [{"severity": "error", "pattern": "verify/rollback 脚本禁止使用 set -e（预期失败不中断），改用 if ! cmd; then failures+=(); fi 模式", "content": s[:80]}]
    return []


def validate(script_path, script_type):
    errors = []
    warnings = []
    status = "pass"

    safe_path = _check_path(script_path)
    if safe_path is None:
        return {"status": "fail", "errors": [f"path not under {SCRIPT_DIR}/: {script_path}"], "warnings": [], "dangerous_commands": []}
    if not os.path.exists(safe_path):
        return {"status": "fail", "errors": [f"script not found: {safe_path}"], "warnings": [], "dangerous_commands": []}

    try:
        if script_type == "bash":
            sc = shutil.which("shellcheck")
            if not sc:
                # shellcheck 为默认必装依赖，缺失即 fail（不降级 bash -n）：语法/规范校验完整性是硬要求
                status = "fail"
                errors.append("shellcheck 未安装（默认必装依赖），bash 校验无法完成；请先安装：Ubuntu/Debian 用 sudo apt-get install shellcheck；RPM 系（麒麟/CentOS/openEuler）用 yum/dnf install shellcheck（麒麟 V10 源内 0.7.0）")
            else:
                # shellcheck 默认主检：-f json 按 level 分流。
                # 注意：shellcheck 0.7.0 的退出码不区分语法错误与非语法告警（info/warning 级也返回 1），
                # 故不依赖退出码 1/2 语义，统一解析 JSON 的 level 字段。
                r = subprocess.run([sc, "-f", "json", safe_path], capture_output=True, text=True, timeout=15)
                try:
                    findings = json.loads(r.stdout or "[]")
                except json.JSONDecodeError:
                    findings = []
                if not findings and r.returncode != 0:
                    status = "fail"
                    errors.append((r.stdout or r.stderr).strip() or "shellcheck 校验失败")
                for f in findings:
                    msg = f"SC{f.get('code', '?')} L{f.get('line', '?')}: {f.get('message', '')}"
                    if f.get("level") == "error":
                        errors.append(msg)
                        status = "fail"
                    else:
                        warnings.append(msg)
                        if status == "pass":
                            status = "warn"
        elif script_type == "python":
            r = subprocess.run([sys.executable, "-m", "py_compile", safe_path], capture_output=True, text=True, timeout=15)
            if r.returncode != 0:
                status = "fail"
                errors.append(r.stderr.strip())
        elif script_type == "ansible":
            cmd = ["ansible-playbook", "--syntax-check", safe_path]
            r = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
            if r.returncode != 0:
                status = "fail"
                errors.append(r.stderr.strip())
        else:
            status = "fail"
            errors.append(f"unsupported script_type: {script_type}")
    except subprocess.TimeoutExpired:
        status = "fail"
        errors.append("validation timed out")
    except FileNotFoundError:
        status = "warn"
        validator_name = {"bash": "bash", "ansible": "ansible-playbook", "python": "python3"}.get(script_type, script_type)
        warnings.append(f"{validator_name} 未安装，语法检查被跳过，仅完成危险命令扫描")

    try:
        with open(safe_path, "r") as f:
            content = f.read()
    except FileNotFoundError:
        return {"status": "fail", "errors": [f"script deleted before scan: {safe_path}"], "warnings": [], "dangerous_commands": []}
    except OSError as e:
        return {"status": "fail", "errors": [f"cannot read script: {e}"], "warnings": [], "dangerous_commands": []}

    dangerous = _scan_dangerous(content)
    if dangerous and status == "pass":
        status = "warn"

    # verify/rollback set-e 硬门（仅 bash 有意义）：命中 → error 升 fail
    if script_type == "bash":
        gate = _scan_verify_set_e_gate(content, safe_path)
        if gate:
            errors.append(gate[0]["pattern"])
            status = "fail"

    return {"status": status, "errors": errors, "warnings": warnings, "dangerous_commands": dangerous}


if __name__ == "__main__":
    if len(sys.argv) < 3:
        print(json.dumps({"status": "fail", "errors": ["usage: validate.py <script_path> <script_type>"], "warnings": [], "dangerous_commands": []}))
        sys.exit(1)
    result = validate(sys.argv[1], sys.argv[2])
    print(json.dumps(result, ensure_ascii=False))
