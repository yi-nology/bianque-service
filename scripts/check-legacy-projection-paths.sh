#!/usr/bin/env bash
# 视图层直引派生工具门禁（批次五百五十六 P3-c）。
#
# 背景：派生逻辑（时间线投影/步骤树/思维流/执行时间线/脑图/瀑布/轮次/轨迹模型）
# 的唯一定义点已收口到 web/src/runtime/projections/。视图层（components/views）
# 若仍直接 import 旧派生路径，投影单源形同虚设——同一概念会在视图与投影层
# 各有一份实现。本门禁把「视图层零直引」变成可执行事实。
#
# 判据：web/src/components/** 与 web/src/views/** 内出现 import 旧派生路径即红——
#   utils/timeline（含子目录 mappers/rounds/findText/queueState/postprocess）
#   utils/stepTree / utils/thoughtStream / utils/execTimeline
#   utils/brain / utils/waterfall / utils/rounds
#   components/workbench/trajectory/trajectoryModel（组件目录内，Task 5 已迁走）
# 测试文件同样判定（管全部，用户裁定 2026-11-11）：测试直引旧路径同样绕过收口。
#
# 豁免：docs/LEGACY_PROJECTION_ALLOWLIST.txt，粒度 = 文件路径<TAB>计数<TAB>理由。
# 计数变大 = 新增债务（红）；变小 = 豁免过期（红）；无理由豁免一律判红。
# 交付时豁免为空——全部派生模块已迁进 runtime/projections/，视图层零直引。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

ALLOWLIST="docs/LEGACY_PROJECTION_ALLOWLIST.txt"
PATTERNS='utils/(timeline|stepTree|thoughtStream|execTimeline|brain|waterfall|rounds)|trajectory/trajectoryModel'
# 判据：import 语句（from '...' / from "..."）引旧派生路径；尾边界 (/|引号) 防
# utils/timelineFoo / utils/brainstorm 这类前缀误命中。
IMPORT_RE="from ['\"'][^'\"']*(${PATTERNS})(/|['\"'])"

# 判定面：components 与 views（views 目前不存在，存在即纳入——防后续新建逃逸）。
DIRS=()
for d in web/src/components web/src/views; do
  [ -d "$d" ] && DIRS+=("$d")
done
[ "${#DIRS[@]}" -gt 0 ] || { echo "legacy-projection-check: 找不到 web/src/components" >&2; exit 1; }

hits="$(grep -rnE "$IMPORT_RE" "${DIRS[@]}" 2>/dev/null || true)"

RC=0

# 实际命中按文件计数。
declare -A ACTUAL=()
if [ -n "$hits" ]; then
  while IFS= read -r line; do
    f="${line%%:*}"
    ACTUAL["$f"]=$(( ${ACTUAL["$f"]:-0} + 1 ))
  done <<< "$hits"
fi

# 读豁免登记（跳过 # 注释与空行；必须 3 个 TAB 字段）。
declare -A EXPECTED=()
if [ -f "$ALLOWLIST" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    f="${line%%$'\t'*}"
    rest="${line#*$'\t'}"
    cnt="${rest%%$'\t'*}"
    reason="${rest#*$'\t'}"
    if [ "$cnt" = "$rest" ] || [ -z "${reason:-}" ] || ! [[ "$cnt" =~ ^[0-9]+$ ]]; then
      echo "legacy-projection-check: 豁免登记格式非法（须为 路径<TAB>计数<TAB>理由）: $line" >&2
      RC=1
      continue
    fi
    if [ -n "${EXPECTED[$f]:-}" ]; then
      echo "legacy-projection-check: 豁免登记重复路径: $f" >&2
      RC=1
      continue
    fi
    EXPECTED["$f"]="$cnt"
  done < "$ALLOWLIST"
fi

# 逐文件核对：实际命中 vs 登记计数，两边都必须恰好相等。
for f in "${!ACTUAL[@]}"; do
  if [ -z "${EXPECTED[$f]:-}" ]; then
    echo "legacy-projection-check: 新增直引未登记豁免（${ACTUAL[$f]} 处）: $f" >&2
    echo "$hits" | grep "^$f:" >&2
    RC=1
  elif [ "${EXPECTED[$f]}" -ne "${ACTUAL[$f]}" ]; then
    echo "legacy-projection-check: 豁免计数漂移（登记 ${EXPECTED[$f]}，实际 ${ACTUAL[$f]}）: $f" >&2
    echo "$hits" | grep "^$f:" >&2
    RC=1
  fi
done
for f in "${!EXPECTED[@]}"; do
  if [ -z "${ACTUAL[$f]:-}" ]; then
    echo "legacy-projection-check: 豁免过期（已无命中，请删登记行）: $f" >&2
    RC=1
  fi
done

if [ "$RC" -ne 0 ]; then
  echo "legacy-projection-check: FAIL —— 视图层投影单源被打破" >&2
  exit 1
fi
echo "legacy-projection-check: PASS（视图层零直引派生工具；豁免登记 ${#EXPECTED[@]} 条全部吻合）"
exit 0
