#!/usr/bin/env bash
# shell 变量名边界门禁：扫「$var 后紧跟多字节字符」的写法（批次四百三十一）。
#
# ⭐ 为什么这条必须机械拦（不是写进纪律就算数）：
#   bash 会把 `$var` **后面紧跟的多字节字符吸进变量名**（`$name（` ⇒ 变量名变成
#   `name（`）⇒ 在 `set -u` 下**直接崩**：unbound variable。
#   ⇒ 崩的地方往往是**报错路径**（门禁的 fail 分支、脚本的错误提示）⇒ 症状是
#     「门禁红了但归因是崩溃」，会被误判成「门禁有判据面」（本轮实弹两次）。
#
#   ⚠️ 该坑在本仓**反复出现**：AGENTS.md 早已记过（批次三百六十七的门禁首跑崩），
#   本轮又在自己新写的脚本里踩了一次 ⇒ 说明「写进纪律」拦不住它，**必须机械拦**。
#
# 判据：`$var`（$ + 合法标识符）后**紧跟** U+0080 以上的字符 ⇒ 报。
#   - `$var(` / `$var ` / `$var"` ⇒ 正常，不报；
#   - `${var}（` ⇒ **安全**（花括号闭合了变量名），不报；
#   - `$(cmd)` / `${{ expr }}` ⇒ 不是 bash 变量，不报。
#
# 扫描范围：仓内 *.sh + Makefile + .gitea/workflows/*.yml（CI 的 run: 块也是 bash）。
# 豁免：KNOWN_EXCEPTIONS（每条写明原因与文件行号；登记与实况须双向一致）。
#
# 退出码：0=通过；1=命中（逐条列出）。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

# 已知豁免（每条：文件:行 ⇒ 原因）。登记与实况必须双向一致：
# 已不命中的登记要删（否则豁免退化成永久免死金牌）。
KNOWN_EXCEPTIONS=""

python3 - "$ROOT" "$KNOWN_EXCEPTIONS" <<'PY'
import os, re, subprocess, sys

root = sys.argv[1]
exceptions = {}
for item in filter(None, sys.argv[2].split()):
    loc, _, reason = item.partition('=')
    exceptions.setdefault(loc.strip(), []).append(reason.strip())

# 扫描目标：仓内 *.sh（git 跟踪 + 未跟踪）+ Makefile + CI workflow。
tracked = subprocess.run(
    ['git', 'ls-files', '--cached', '--others', '--exclude-standard', '*.sh'],
    capture_output=True, text=True,
).stdout.split()
targets = sorted(set(tracked + ['Makefile'] +
                     [p for p in subprocess.run(
                         ['git', 'ls-files', '.gitea/workflows/*.yml'],
                         capture_output=True, text=True).stdout.split()]))

var_re = re.compile(r'\$[A-Za-z_][A-Za-z0-9_]*')
# ⭐ heredoc 起始要**区分引号版**：
#   - `<<'EOF'`（引号版）⇒ 体里的 `$var` **不展开**（是字面量）⇒ 体应跳过；
#   - `<<EOF`（非引号版）⇒ 体里的 `$var` **照样展开** ⇒ 体**必须扫**
#     （实弹：判据一开始把两种都跳过 ⇒ 注入在 `<<EOF` 体里的违规**漏报**
#      ⇒ 门禁首跑必红的纪律又救了一次）。
heredoc_quoted_re = re.compile(r"<<-?\s*(['\"])([A-Za-z_][A-Za-z0-9_]*)\1")
heredoc_plain_re = re.compile(r"<<-?\s*([A-Za-z_][A-Za-z0-9_]*)\s*$")
hits = []

for t in targets:
    path = os.path.join(root, t)
    if not os.path.isfile(path):
        continue
    with open(path, encoding='utf-8', errors='replace') as fh:
        lines = fh.read().split('\n')
    skip_until = None
    for i, line in enumerate(lines, 1):
        stripped = line.strip()
        if skip_until is not None:
            if stripped == skip_until:
                skip_until = None
            continue
        if stripped.startswith('#'):
            continue
        m = heredoc_quoted_re.search(line)
        if m:
            skip_until = m.group(2)   # 引号版 heredoc：体不展开 ⇒ 跳过
            continue
        # 非引号版 heredoc：体照样要扫 ⇒ 不进入跳过态
        # 只看代码部分（去掉行尾注释；本仓无 URL 里的 # 形态）
        code = line.split('#', 1)[0]
        for vm in var_re.finditer(code):
            nxt = code[vm.end():vm.end() + 1]
            if not nxt or ord(nxt[0]) < 128:
                continue
            loc = f'{t}:{i}'
            if loc in exceptions:
                continue
            hits.append(
                f'{loc}: ${vm.group(0)[1:]} 后紧跟 U+{ord(nxt[0]):04X}（{nxt}）——'
                f'bash 会把多字节字符吸进变量名 ⇒ set -u 下 unbound variable'
            )

if hits:
    print('check-shell-var-boundary: 命中以下写法（bash 会崩在报错路径上）：', file=sys.stderr)
    for h in hits:
        print('  ' + h, file=sys.stderr)
    print('  修法：用 ${var} 显式闭合变量名', file=sys.stderr)
    sys.exit(1)
print(f'check-shell-var-boundary: 通过（{len(targets)} 个 shell 载体中无「$var+多字节字符」写法）')
PY
