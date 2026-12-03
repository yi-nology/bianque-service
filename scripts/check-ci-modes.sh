#!/usr/bin/env bash
# 门禁面清单一致性门禁（批次五百四十八）：docs/ci-modes.tsv ↔ Makefile 目标 双向钉死。
#
# 背景：门禁清单此前**只存在于 Makefile 的一行依赖里**（28 个目标挤成一行，续行拼）——
# 「有哪些门禁、哪道门禁属于哪一面」没有可读的声明面，于是：
#   ① 想「只跑静态门禁」只能手挑目标（手挑 = 分叉，且手挑清单没人复核）；
#   ② CI 只能整体跑一次，慢门禁（覆盖率/漏洞/前端）拖累快门禁；
#   ③ 清单被掏空或漏项只能靠肉眼（门禁空转的经典形态）。
# dsh 的做法（scripts/run-gates.ts）：一份 runner + mode 清单 + 依赖图，CI 按面拆 job。
#
# 判据（每条独立可杀红）：
#   J1 清单里每个 mode 在 Makefile 有同名目标（防 typo：mode 静默跑空）。
#   J2 每个 mode 目标的依赖集 == 清单声明集（多一个/少一个都红）。
#   J3 每道门禁**恰好**属于一个 mode（重复登记 = 两处主人；漏登记 = 清单外暗门）。
#   J4 ci-verify 的依赖集 == 全部 mode 名（不许绕过 mode 直接挂门禁——单一事实源）。
#   J5 mode 数 / 每 mode 门禁数 / 门禁总数下限（防空转：清单被掏空）。
#   J6 清单里的门禁在 Makefile 有同名目标（防 typo：门禁静默跑空）。
#
# 退出码：0=一致；1=存在分叉（逐条列出）。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

MAKEFILE="Makefile"
MANIFEST="docs/ci-modes.tsv"
MIN_MODES=3
MIN_GATES_PER_MODE=1
MIN_TOTAL_GATES=10

RC=0
fail() { echo "ci-modes: $*" >&2; RC=1; }

[ -f "$MAKEFILE" ] || { echo "ci-modes: 找不到 ${MAKEFILE}" >&2; exit 1; }
[ -f "$MANIFEST" ] || { echo "ci-modes: 找不到 ${MANIFEST}（门禁面清单是单一事实源）" >&2; exit 1; }

# ── Makefile 目标 → 依赖集（共用源：scripts/lib/makefile-targets.sh）──────────
# 解析口径只此一份——两个门禁各写一份 awk = 两个真相源 = 必然漂。
# shellcheck source=scripts/lib/makefile-targets.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib/makefile-targets.sh"

# ── 清单解析 ────────────────────────────────────────────────────────────────
modes_raw="$(grep -vE '^[[:space:]]*(#|$)' "$MANIFEST")"
mode_count="$(printf '%s\n' "$modes_raw" | grep -c . || true)"

if [ "$mode_count" -lt "$MIN_MODES" ]; then
  fail "门禁面只有 ${mode_count} 道（下限 ${MIN_MODES}）——清单被掏空 = 门禁空转"
fi

declared_gates=""   # 全集（去重前，用于统计与 J3）
all_gates=""        # 全集（去重后）
for m in $(printf '%s\n' "$modes_raw" | cut -f1); do
  gates_line="$(printf '%s\n' "$modes_raw" | awk -F'\t' -v m="$m" '$1 == m { print $2 }')"
  gates="$(printf '%s\n' "$gates_line" | tr ',' ' ')"
  n="$(printf '%s\n' "$gates" | grep -c . || true)"
  if [ "$n" -lt "$MIN_GATES_PER_MODE" ]; then
    fail "门禁面 ${m} 声明了 ${n} 道门禁（下限 ${MIN_GATES_PER_MODE}）——空面 = 静默跳过"
  fi
  declared_gates="$declared_gates $gates"

  # J1：mode 目标存在
  if ! makefile_target_exists "$m"; then
    fail "清单里的门禁面 ${m} 在 Makefile 里没有同名目标（typo？该面会静默跑空）"
    continue
  fi
  # J2：目标依赖集 == 声明集
  actual="$(makefile_target_deps "$m" | tr '\n' ' ')"
  expect="$(printf '%s\n' "$gates" | tr ' ' '\n' | grep -vE '^$' | sort -u | tr '\n' ' ')"
  if [ "$actual" != "$expect" ]; then
    fail "门禁面 ${m} 的 Makefile 依赖集 ≠ 清单声明集："
    fail "  Makefile: ${actual}"
    fail "  清单    : ${expect}"
  fi
  # J6：门禁目标存在
  for g in $gates; do
    if ! makefile_target_exists "$g"; then
      fail "门禁面 ${m} 里的门禁 ${g} 在 Makefile 里没有同名目标（typo？该门禁静默跑空）"
    fi
  done
done

all_gates="$(printf '%s\n' "$declared_gates" | tr ' ' '\n' | grep -vE '^$' | sort -u)"

# J3：每道门禁恰好属于一个 mode
dupes="$(printf '%s\n' "$declared_gates" | tr ' ' '\n' | grep -vE '^$' | sort | uniq -d)"
if [ -n "$dupes" ]; then
  for d in $dupes; do
    fail "门禁 ${d} 被登记在多个门禁面上（一道门禁两个主人 = 清单有两个真相源）"
  done
fi

total_gates="$(printf '%s\n' "$all_gates" | grep -c . || true)"
if [ "$total_gates" -lt "$MIN_TOTAL_GATES" ]; then
  fail "清单只登记了 ${total_gates} 道门禁（下限 ${MIN_TOTAL_GATES}）——清单被掏空 = 门禁空转"
fi

# J4：ci-verify 只依赖门禁面（不许绕过面直接挂门禁）
if ! makefile_target_exists "ci-verify"; then
  fail "Makefile 里没有 ci-verify 目标（CI 门禁聚合面不在）"
else
  verify_deps="$(makefile_target_deps "ci-verify" | tr '\n' ' ')"
  mode_names="$(printf '%s\n' "$modes_raw" | cut -f1 | sort -u | tr '\n' ' ')"
  if [ "$verify_deps" != "$mode_names" ]; then
    fail "ci-verify 的依赖集 ≠ 清单登记的门禁面集合（绕过面直接挂门禁 = 清单会漂）："
    fail "  Makefile: ${verify_deps}"
    fail "  清单    : ${mode_names}"
  fi
  # 聚合展开后的门禁集必须与清单全集一致（漏挂/多挂都红）
  expanded=""
  for m in $verify_deps; do
    expanded="$expanded $(makefile_target_deps "$m" | tr '\n' ' ')"
  done
  expanded_u="$(printf '%s\n' "$expanded" | tr ' ' '\n' | grep -vE '^$' | sort -u | tr '\n' ' ')"
  expect_u="$(printf '%s\n' "$all_gates" | tr '\n' ' ')"
  if [ "$expanded_u" != "$expect_u" ]; then
    fail "ci-verify 展开后的门禁集 ≠ 清单全集（漏挂的门禁不会进 CI，或清单里有 CI 不跑的门禁）"
  fi
fi

if [ "$RC" -ne 0 ]; then
  echo "ci-modes: 不一致（清单 ${MANIFEST} ↔ Makefile 目标面不一致）" >&2
  exit 1
fi
echo "ci-modes: 通过（${mode_count} 道门禁面 / ${total_gates} 道门禁；清单与 Makefile 双向一致）"
exit 0
