#!/usr/bin/env bash
# Makefile 引用面一致性门禁：Makefile 里出现的仓内脚本路径（*.sh / *.mjs）
# 必须**存在**且**被 git 跟踪**。
#
# 背景（2026-10-20 实弹，本轮事故的兄弟形态）：`make check` / `make verify` 聚合里
# 有个 `api-body-types-check` 目标，其实现是
#   `cd web && node scripts/check-api-body-types.mjs`
# 而 **`web/scripts/check-api-body-types.mjs` 从未被任何提交跟踪**
# （`git log --all -- web/scripts` 0 命中；非 .gitignore；文件 7750 字节只在工作树）。
# 在隔离 worktree（`git worktree add --detach /tmp/bq-head-check HEAD`）实测：
# fresh clone 上该脚本不存在 → 目标必红 → **`make check` / `make verify` 必红**。
# 即 **HEAD 自身不自洽**——目标由 5bceb207 引入，脚本从未入库。
#
# 判据（为什么必须查「被跟踪」而不能只查「存在」）：
#   缺陷的本质是 **fresh clone 上不存在**。只查「工作树存在」会**恒绿**——
#   工作树里那份文件恰恰是别人**未提交**的产物，恒绿是最危险的假绿
#   （门禁看着在跑，实际它保护的那个面在别人 clone 上不存在）。
#   所以判据 = 文件存在 **且** `git ls-files --error-unmatch` 命中（索引或 HEAD）。
#
# 判据 2（豁免双向一致）：已知未入库的路径登记在 EXEMPT_UNTRACKED。
#   登记项若已被跟踪 → 要求移除登记（免死金牌是门禁腐化的头号形态）；
#   登记项若连文件都不在了 → 更严重，直接红。
#
# 扫描范围：只取 .sh / .mjs 后缀的路径 token（脚本类引用是本缺陷的形态；
# 产物目录如 tools/dist、web/dist、bin/ 随构建产生，不在扫描范围内）。
# 路径基准：Makefile 里有两种写法——相对仓库根（`bash scripts/x.sh`）与
# 相对 web/（`cd web && node scripts/x.mjs`）。两种基准都查，命中哪个算哪个。
#
# 退出码：0=通过；1=引用了不存在/未入库的脚本，或豁免登记与实况不符。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

MAKEFILE="Makefile"

# 已知豁免（未入库的引用）：路径 + 原因必须写清楚，豁免本身也是一份声明。
#   web/scripts/check-api-body-types.mjs —— 批次三百六十（并发会话）的门禁脚本，
#   产物已在工作树但未提交；其 Makefile 目标已改为「存在才跑、否则明确 WARN」。
#   该脚本入库后请从本列表移除（移除即恢复严判）。
EXEMPT_UNTRACKED="web/scripts/check-api-body-types.mjs"

[ -f "$MAKEFILE" ] || { echo "makefile-refs-check: 找不到 $MAKEFILE" >&2; exit 1; }

# 扫 Makefile 里的脚本路径 token：先剥掉整行注释与行内 # 注释（注释里的路径
# 不是引用），再取 *.sh / *.mjs 结尾的 token。
tokens="$(sed -E 's/#.*$//' "$MAKEFILE" |
  grep -oE '[A-Za-z0-9_./-]+\.(sh|mjs)' | sort -u || true)"

if [ -z "$tokens" ]; then
  echo "makefile-refs-check: 未扫到任何脚本路径 token（$MAKEFILE 结构变了？）" >&2
  exit 1
fi

RC=0

# 先解析所有 token 的仓内真实路径：
#   - 解析不出来的 = 引用了不存在的脚本（直接红）；
#   - 解析出来的按 real 路径**去重**——同一文件可能被两种写法各引用一次
#     （`web/scripts/x.mjs` 与 `cd web && node scripts/x.mjs` 解析到同一 real），
#     不去重就会把同一个问题报两遍（噪音会让真问题被淹没）。
missing_toks=""
resolved=""
for tok in $tokens; do
  if [ -f "$ROOT/$tok" ]; then
    resolved="$resolved $tok"
  elif [ -f "$ROOT/web/$tok" ]; then
    resolved="$resolved web/$tok"
  else
    missing_toks="$missing_toks $tok"
  fi
done
resolved="$(printf '%s\n' $resolved | sort -u)"
missing_toks="$(printf '%s\n' $missing_toks | sort -u)"

for tok in $missing_toks; do
  echo "makefile-refs-check: $MAKEFILE 引用了不存在的脚本 '$tok'" >&2
  echo "  判据：Makefile 目标引用的脚本必须存在——fresh clone 上不存在 = 该门禁必红" >&2
  RC=1
done

for real in $resolved; do
  if git ls-files --error-unmatch -- "$real" >/dev/null 2>&1; then
    # 已跟踪：正常。若在豁免清单里，要求移除登记。
    case " $EXEMPT_UNTRACKED " in
      *" $real "*)
        echo "makefile-refs-check: 豁免项 '$real' 已被 git 跟踪 —— 请从 EXEMPT_UNTRACKED 移除" >&2
        echo "  判据：豁免登记与实况必须双向一致，否则登记会退化成永久免死金牌" >&2
        RC=1
        ;;
    esac
    continue
  fi

  # 未跟踪：必须在豁免清单里，否则是「fresh clone 必红」的缺陷。
  case " $EXEMPT_UNTRACKED " in
    *" $real "*) ;;
    *)
      echo "makefile-refs-check: $MAKEFILE 引用的 '$real' 未被 git 跟踪" >&2
      echo "  判据：引用的脚本必须入库——否则 fresh clone 上该门禁必红（假绿：工作树有、clone 无）" >&2
      RC=1
      ;;
  esac
done

# 豁免项反向校验：登记了但文件已不在（被删 / 改名）→ 更严重。
for e in $EXEMPT_UNTRACKED; do
  if [ ! -f "$ROOT/$e" ]; then
    echo "makefile-refs-check: 豁免项 '$e' 在工作树已不存在" >&2
    echo "  处置：若该脚本已废弃请连同 Makefile 引用一起删；若被改名请更新豁免登记" >&2
    RC=1
  fi
done

if [ "$RC" = "0" ]; then
  echo "makefile-refs-check: 通过（Makefile 引用的 $(printf '%s\n' "$tokens" | wc -l | tr -d ' ') 个脚本路径均存在且已入库）"
fi
exit $RC
