#!/usr/bin/env bash
# 台账段号连续性门禁：docs/PRODUCT_EVOLUTION_20261020.md 的 §8.N 段号必须
# 连续无缺口；重复段号必须逐个登记在 KNOWN_DUPLICATES（登记 = 显式承认的债）。
#
# 背景（2026-10-20 实弹，本轮事故）：台账的 §8.14 / §8.15 / §8.16 三段
# （共 380 行实质内容）**只存在于工作树，在任何 git 对象中都不存在**——
#   - `git log --all -S"### 8.14 本轮" -- <台账>` → 0 命中；
#   - 全 blob 扫描（git cat-file --batch-all-objects）+ git fsck --lost-found
#     → 0 命中，**不可从任何 git 对象恢复**；
#   - 逐提交 section 集合对比：5bceb207(14:37) = {8.1..8.13}，
#     dff54c86(17:07) = {8.1..8.13, 8.17} —— **§8.14–8.16 被整段跳过**，
#     后续 4 个提交一路继承这个缺口。
# 成因：并发会话用**部分暂存**（git hash-object -w + git update-index --cacheinfo）
# 只取本轮增量，在 §8.17 段落后**没有把工作树里他人已写入的 §8.14–8.16 一起带上**。
#
# 为什么这个门禁能抓住它：台账是**追加型**文档（§8.N 单调递增），所以
# 「某段没进 git」在段号上表现为**一个洞**——比逐行内容比对便宜得多，
# 且不依赖任何外部快照（对比：内容比对要维护基线快照，快照本身也会丢）。
#
# 判据：
#   1. 段号集合必须覆盖 1..max（**无缺口**）；
#   2. 重复段号必须登记在 KNOWN_DUPLICATES，且**双向一致**：
#      登记项若已不再重复 → 要求移除登记（免死金牌是门禁腐化的头号形态）。
#
# 退出码：0=通过；1=有缺口 / 有未登记重复 / 登记项与实况不符。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

LEDGER="docs/PRODUCT_EVOLUTION_20261020.md"

# 已知重复段号（历史债）：台账里这些 §8.N 出现两次。
#   §8.12 —— 12:31–13:10 与 12:55–13:40 两轮各写了一段。
#   §8.19 —— 18:00–18:40 与 18:30–19:20 两轮各写了一段。
# 跨文档引用点密集（台账内 §8.12×9、§8.19×3；BATCHES.md / CHANGELOG.md 也有
# 引用），盲目改号会打断既有引用——重编号需单独一轮并同步修引用，
# 本门禁只负责**暴露**（登记即显式承认，不是「静默放过」）。
# 还清方式：给重复的其中一段改号 → 同步修全部引用 → 从本列表移除该条。
KNOWN_DUPLICATES="8.12 8.19"

[ -f "$LEDGER" ] || { echo "ledger-sections-check: 找不到 $LEDGER" >&2; exit 1; }

all_secs="$(grep -oE '^### 8\.[0-9]+' "$LEDGER" | sed -E 's/^### //' || true)"
[ -n "$all_secs" ] || {
  echo "ledger-sections-check: 扫不到任何 §8.N 段（$LEDGER 结构变了？）" >&2
  exit 1
}

RC=0

# --- 判据 1：无缺口 -------------------------------------------------------
max_num="$(printf '%s\n' "$all_secs" | sed -E 's/^8\.//' | sort -n | tail -1)"
missing=""
for i in $(seq 1 "$max_num"); do
  printf '%s\n' "$all_secs" | grep -qxF "8.$i" || missing="$missing 8.$i"
done
if [ -n "$missing" ]; then
  echo "ledger-sections-check: 台账段号缺口 —— 缺 §$missing" >&2
  echo "  判据：台账是追加型文档，段号连续；缺号 = 某段没进 git（并发部分暂存的已知失效形态）" >&2
  echo "  处置：从工作树或备份把缺段补回，并确认该段随提交一起入库" >&2
  RC=1
fi

# --- 判据 2：重复段号必须已登记（双向一致）------------------------------
# 注意：必须先 sort —— 台账里两处重复段号（§8.12 在 1248/1344 行、§8.19 在
# 2250/2450 行）都**不相邻**，`uniq -d` 只能查相邻重复，会静默漏检。
dup_secs="$(printf '%s\n' "$all_secs" | sort | uniq -d || true)"

for k in $KNOWN_DUPLICATES; do
  if ! printf '%s\n' "$dup_secs" | grep -qxF "$k"; then
    echo "ledger-sections-check: 登记项 §$k 已不再重复 —— 请从 KNOWN_DUPLICATES 移除" >&2
    echo "  判据：登记项与实况必须双向一致，否则登记会退化成永久免死金牌" >&2
    RC=1
  fi
done

for d in $dup_secs; do
  case " $KNOWN_DUPLICATES " in
    *" $d "*) ;;
    *)
      echo "ledger-sections-check: 重复段号 §$d 未登记在 KNOWN_DUPLICATES" >&2
      echo "  处置：重编号该段并同步修全部引用后，把新号登记进来" >&2
      RC=1
      ;;
  esac
done

if [ "$RC" = "0" ]; then
  echo "ledger-sections-check: 通过（§8.1..§8.$max_num 连续无缺口；已登记重复：${KNOWN_DUPLICATES:-无}）"
fi
exit $RC
