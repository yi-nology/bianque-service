#!/usr/bin/env python3
"""架构治理检查器（批次四十六，对标 ZCode architecture:check）。

消费 docs/architecture-policy.yaml 的 rules 段逐条执行：
  - forbid_import_regex：Go 导入扫描（scope 目录递归，ignore_test 跳过 _test.go）；
  - forbid_call_regex：源码调用扫描（web 侧 fetch 纪律），allow_paths 白名单；
  - thresholds.scan_roots：超长文件清单（报告口径，不阻断）。

违反任一阻断性规则 → 非零退出并列出全部违规；--report 只看超长清单。
"""
import fnmatch
import json
import os
import re
import sys

try:
    import yaml
except ImportError:  # pragma: no cover
    sys.exit("需要 PyYAML：pip3 install pyyaml（或 brew 安装 python 后自带 pip）")

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
POLICY = os.path.join(ROOT, "docs", "architecture-policy.yaml")


def load_policy():
    with open(POLICY, encoding="utf-8") as f:
        return yaml.safe_load(f)


def iter_files(roots, includes, ignore_test):
    for root in roots:
        base = os.path.join(ROOT, root)
        if os.path.isfile(base):
            yield base.replace(ROOT + os.sep, "")
            continue
        for dirpath, _dirs, files in os.walk(base):
            for fn in files:
                if not any(fnmatch.fnmatch(fn, pat) for pat in includes):
                    continue
                if ignore_test and fn.endswith("_test.go"):
                    continue
                yield os.path.join(dirpath, fn)


def check_rule(rule):
    """返回违规清单 [{path, line, text}]。"""
    violations = []
    import_re = re.compile(rule["forbid_import_regex"]) if rule.get("forbid_import_regex") else None
    call_re = re.compile(rule["forbid_call_regex"]) if rule.get("forbid_call_regex") else None
    allow = [os.path.normpath(p) for p in rule.get("allow_paths", [])]
    for path in iter_files(rule["scope"], rule.get("include", ["*.go"]), rule.get("ignore_test", False)):
        rel = os.path.relpath(path, ROOT)
        if call_re is not None and any(rel.startswith(a) or "/" + a.strip("./") + "/" in path for a in allow):
            continue
        with open(path, encoding="utf-8", errors="replace") as f:
            for lineno, line in enumerate(f, 1):
                if import_re is not None and import_re.search(line):
                    violations.append({"path": rel, "line": lineno, "text": line.strip()})
                elif call_re is not None and call_re.search(line):
                    violations.append({"path": rel, "line": lineno, "text": line.strip()})
    return violations


def long_files_report(scan_roots, limit):
    hits = []
    for root in scan_roots:
        base = os.path.join(ROOT, root)
        if os.path.isfile(base):
            with open(base, encoding="utf-8", errors="replace") as f:
                n = sum(1 for _ in f)
            if n > limit:
                hits.append((root.replace(ROOT + os.sep, ""), n))
            continue
        for dirpath, _dirs, files in os.walk(base):
            if "node_modules" in dirpath or "dist" in dirpath.split(os.sep):
                continue
            for fn in files:
                if not fn.endswith((".go", ".ts", ".tsx")):
                    continue
                p = os.path.join(dirpath, fn)
                with open(p, encoding="utf-8", errors="replace") as f:
                    n = sum(1 for _ in f)
                if n > limit:
                    hits.append((p.replace(ROOT + os.sep, ""), n))
    return sorted(hits, key=lambda x: -x[1])


def main():
    report_only = "--report" in sys.argv
    policy = load_policy()
    failed = False
    for rule in policy.get("rules", []):
        violations = check_rule(rule)
        if violations:
            failed = True
            print(f"❌ {rule['id']}：{rule.get('desc', '')}")
            for v in violations[:10]:
                print(f"   {v['path']}:{v['line']}: {v['text'][:120]}")
            if len(violations) > 10:
                print(f"   …另有 {len(violations) - 10} 处")
        else:
            print(f"✅ {rule['id']}")
    th = policy.get("thresholds") or {}
    if report_only and th.get("scan_roots"):
        limit = th.get("max_file_lines", 1200)
        print(f"\n── 超长文件清单（>{limit} 行，报告口径）──")
        for path, n in long_files_report(th["scan_roots"], limit):
            print(f"  {n:5d}  {path}")
    if failed:
        sys.exit(1)
    print("\n架构治理检查通过。")


if __name__ == "__main__":
    main()
