#!/usr/bin/env bash
# 视图层直引派生工具门禁（批次五百五十六 P3-c）。
#
# 背景：派生逻辑（时间线投影/步骤树/思维流/执行时间线/脑图/瀑布/轮次/轨迹模型）
# 的唯一定义点已收口到 web/src/runtime/projections/。视图层（components/views）
# 若仍直接 import 旧派生路径，投影单层形同虚设——同一概念会在视图与投影层
# 各有一份实现。本门禁把「视图层零直引」变成可执行事实。
#
# 判据（web/src/components/** 与 web/src/views/** 内）：
#   ① import 路径指向旧 utils 派生模块：
#      utils/timeline（含子目录 mappers/rounds/findText/queueState/postprocess）、
#      utils/stepTree、utils/thoughtStream、utils/execTimeline、
#      utils/brain、utils/waterfall、utils/rounds；
#   ② import 路径指向组件目录内的旧派生模块 trajectoryModel。历史形态有两种：
#      './trajectoryModel'（同目录相对路径，迁移前 TrajectoryPanel 的真实写法）与
#      '.../trajectory/trajectoryModel'；新家 'runtime/projections/trajectoryModel'
#      不算命中。
# 测试文件同样判定（管全部，用户裁定 2026-11-11）：测试直引旧路径同样绕过收口。
#
# 三条实现纪律（都是实弹踩出来的，别简化掉）：
#   · 判定前必须**剥注释**：注释里出现的 from '../utils/xxx' 是说明文字不是依赖
#     （仓内 check-probe-semantics.sh 同一教训：门禁假红比没有门禁更糟）。
#   · 判定面**不含** web/src/runtime/projections/：那里的旧路径 import 是「搬迁前
#     实现对照」用的金标准 oracle，不是视图依赖。
#   · 本脚本**不得使用 bash4 专有语法**（declare -A / mapfile 等）：macOS 系统
#     bash 3.2 下 'declare -A' 报错而脚本继续跑并打印 PASS 退出 0——门禁静默空转
#     （最坏形态：看起来在管，实际没管）。计数与比对一律走 awk，不依赖关联数组。
#
# 豁免：docs/LEGACY_PROJECTION_ALLOWLIST.txt，粒度 = 文件路径<TAB>计数<TAB>理由。
# 计数变大 = 新增债务（红）；变小 = 豁免过期（红）；无理由豁免一律判红。
# 交付时豁免为空——全部派生模块已迁进 runtime/projections/，视图层零直引。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

ALLOWLIST="docs/LEGACY_PROJECTION_ALLOWLIST.txt"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

# 判定面：components 与 views（views 目前不存在，存在即纳入——防后续新建逃逸）。
DIRS=""
for d in web/src/components web/src/views; do
  if [ -d "$d" ]; then
    DIRS="$DIRS $d"
  fi
done
if [ -z "$DIRS" ]; then
  echo "legacy-projection-check: 找不到 web/src/components" >&2
  exit 1
fi

# ── 剥注释（// 行注释 + /* */ 块注释），保留字符串字面量原样，行数与输入一致 ──
cat > "$TMP_DIR/strip.awk" <<'AWK'
BEGIN { in_block = 0 }
{
  line = $0
  out = ""
  n = length(line)
  i = 1
  while (i <= n) {
    c = substr(line, i, 1)
    if (in_block) {
      if (c == "*" && substr(line, i + 1, 1) == "/") { in_block = 0; i += 2; continue }
      i++
      continue
    }
    if (c == "/" && substr(line, i + 1, 1) == "*") { in_block = 1; i += 2; continue }
    if (c == "/" && substr(line, i + 1, 1) == "/") { break }
    if (c == "\"" || c == "'" || c == "`") {
      q = c
      out = out c
      i++
      while (i <= n) {
        d = substr(line, i, 1)
        if (d == "\\" && i < n) { out = out d substr(line, i + 1, 1); i += 2; continue }
        out = out d
        i++
        if (d == q) break
      }
      continue
    }
    out = out c
    i++
  }
  print out
}
AWK

# ① 旧 utils 派生模块：utils/timeline 系、utils/stepTree、utils/thoughtStream、
#    utils/execTimeline、utils/brain、utils/waterfall、utils/rounds。
RE_UTILS="from ['\"][^'\"]*utils/(timeline|stepTree|thoughtStream|execTimeline|brain|waterfall|rounds)(/|['\"])"
# ② 组件目录内的旧 trajectoryModel（含同目录 './trajectoryModel' 形态）。
RE_TRAJ="from ['\"][^'\"]*trajectoryModel['\"]"
# 新家排除：runtime/projections/ 下的同名模块是收敛后的正确路径，不算直引。
RE_NEWHOME="runtime/projections/"

HITS="$TMP_DIR/hits"
: > "$HITS"
for d in $DIRS; do
  find "$d" -type f \( -name '*.ts' -o -name '*.tsx' \) -print | while IFS= read -r f; do
    awk -f "$TMP_DIR/strip.awk" "$f" | grep -nE "$RE_UTILS" | sed "s|^|$f:|" >> "$HITS"
    awk -f "$TMP_DIR/strip.awk" "$f" | grep -nE "$RE_TRAJ" | grep -vE "$RE_NEWHOME" | sed "s|^|$f:|" >> "$HITS"
  done
done
sort -u "$HITS" > "$TMP_DIR/hits.sorted"

# ── 读豁免登记（跳过 # 注释与空行；必须 3 个 TAB 字段）──
EXP="$TMP_DIR/expected.tsv"
: > "$EXP"
RC=0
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
    if grep -qF "$f" "$EXP"; then
      echo "legacy-projection-check: 豁免登记重复路径: $f" >&2
      RC=1
      continue
    fi
    printf '%s\t%s\n' "$f" "$cnt" >> "$EXP"
  done < "$ALLOWLIST"
fi

# ── 实际命中按文件计数 ──
ACT="$TMP_DIR/actual.tsv"
awk -F: 'NF >= 2 { cnt[$1]++ } END { for (f in cnt) printf "%s\t%d\n", f, cnt[f] }' "$TMP_DIR/hits.sorted" | sort > "$ACT"

# ── 双向核对：实际 vs 登记，计数必须恰好相等 ──
awk -F'\t' -v expfile="$EXP" '
  FILENAME == expfile { want[$1] = $2; seen[$1] = 1; next }
  { act[$1] = $2 }
  END {
    rc = 0
    for (f in act) {
      if (!(f in seen)) {
        printf "legacy-projection-check: 新增直引未登记豁免（%s 处）: %s\n", act[f], f
        rc = 1
      } else if (want[f] != act[f]) {
        printf "legacy-projection-check: 豁免计数漂移（登记 %s，实际 %s）: %s\n", want[f], act[f], f
        rc = 1
      }
    }
    for (f in seen) {
      if (!(f in act)) {
        printf "legacy-projection-check: 豁免过期（已无命中，请删登记行）: %s\n", f
        rc = 1
      }
    }
    printf "%d\n", rc
  }
' "$EXP" "$ACT" > "$TMP_DIR/diff.out"
DIFF_RC="$(tail -1 "$TMP_DIR/diff.out")"
if [ "$DIFF_RC" != "0" ]; then
  # BSD head 不支持 -n -1（macOS 会报 illegal line count）——用 sed 去掉末行结论码。
  sed '$d' "$TMP_DIR/diff.out" >&2
  RC=1
fi

if [ "$RC" -ne 0 ]; then
  echo "legacy-projection-check: FAIL —— 视图层投影单源被打破" >&2
  if [ -s "$TMP_DIR/hits.sorted" ]; then
    echo "命中明细：" >&2
    cat "$TMP_DIR/hits.sorted" >&2
  fi
  exit 1
fi
echo "legacy-projection-check: PASS（视图层零直引派生工具；豁免登记 $(wc -l < "$EXP" | tr -d ' ') 条全部吻合）"
exit 0
