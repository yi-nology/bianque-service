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
# 豁免语义（本次实弹踩出来的关键形态）：
#   「已知未入库」的引用在**两种环境**下表现不同，而它们是**同一件事**：
#     - 开发者工作树：文件**存在**但**未被 git 跟踪**；
#     - fresh clone（CI / 别人 clone）：文件**根本不存在**。
#   豁免若只在「文件存在」时生效 → 门禁在 **fresh clone 上必然假红**
#   （本轮首版正是这么红的：豁免项被当成「引用了不存在的脚本」）。
#   ⇒ 豁免按 **Makefile 里的 token 形态**判定，且**先于存在性判定**：
#     token 命中豁免 → 放过（两种环境形态都放过）；
#     豁免登记的路径**已被跟踪** → 报错要求退休这条登记（免死金牌是门禁腐化的头号形态）。
#   代价（明写取舍）：「豁免项被删」与「豁免项从未入库」在 fresh clone 上
#   **不可区分**，故不报「被删」——只能报「已入库却仍登记」。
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

# 已知豁免（未入库的引用）：登记的是**仓内真实路径**，原因必须写清楚，豁免本身也是一份声明。
#
# ⚠️ 当前为空——**第一条豁免已于 2026-10-24 退休**（批次四百二十三）：
#   web/scripts/check-api-body-types.mjs —— 批次三百六十（并发会话）的门禁脚本，
#   当时产物在工作树但未入库，故登记豁免；其 Makefile 目标同期被改成
#   「存在才跑、否则明确 WARN」（脚本缺失 ⇒ 门禁面静默消失且无人知）。
#   该脚本已于 **070d0eea**（2026-10-22「并发会话在途工作统一落库」）入库 ⇒
#   豁免的两个前提（① 未入库 ② 目标为 WARN 守卫）**同时失效**：
#     - 豁免继续留着 ⇒ 本门禁**恒红**（豁免退休检查命中「已入库却仍登记」），
#       从 070d0eea 起红了 **37 个提交**无人知（CI 不跑本门禁，见
#       scripts/check-ci-gate-parity.sh 与批次四百二十三台账）；
#     - WARN 守卫继续留着 ⇒ 脚本若被误删，门禁面**静默消失**（假绿）。
#   ⇒ 本轮两处一并退休：豁免清空（恢复严判）+ Makefile 守卫改成「缺失即红」。
#   机制保留（空列表 ⇒ is_exempt 永不命中 ⇒ 严判生效），将来若再出现
#   「已知未入库」的引用，按同样格式登记并写清退休条件。
EXEMPT_UNTRACKED=""

[ -f "$MAKEFILE" ] || { echo "makefile-refs-check: 找不到 $MAKEFILE" >&2; exit 1; }

# 豁免判定：Makefile 里同一文件可能有两种写法（相对仓根 / 相对 web/），
# 登记的是仓内路径，故两种写法都要认。
is_exempt() {
  local tok="$1" e
  for e in $EXEMPT_UNTRACKED; do
    [ "$tok" = "$e" ] && return 0
    [ "web/$tok" = "$e" ] && return 0
  done
  return 1
}

# 扫 Makefile 里的脚本路径 token：先剥掉整行注释与行内 # 注释（注释里的路径
# 不是引用），再取 *.sh / *.mjs 结尾的 token。
tokens="$(sed -E 's/#.*$//' "$MAKEFILE" |
  grep -oE '[A-Za-z0-9_./-]+\.(sh|mjs)' | sort -u || true)"

if [ -z "$tokens" ]; then
  echo "makefile-refs-check: 未扫到任何脚本路径 token（$MAKEFILE 结构变了？）" >&2
  exit 1
fi

RC=0
checked=0

# --- 豁免登记的退休检查（双向一致：已入库 ⇒ 登记该退休）-----------------
for e in $EXEMPT_UNTRACKED; do
  if git ls-files --error-unmatch -- "$e" >/dev/null 2>&1; then
    echo "makefile-refs-check: 豁免项 '$e' 已被 git 跟踪 —— 请从 EXEMPT_UNTRACKED 移除" >&2
    echo "  判据：豁免登记与实况必须双向一致，否则登记会退化成永久免死金牌" >&2
    RC=1
  fi
done

for tok in $tokens; do
  # 豁免优先：命中即放过（工作树「存在但未跟踪」与 fresh clone「不存在」同源）。
  if is_exempt "$tok"; then
    continue
  fi

  # 解析仓内真实路径：先按仓库根，再按 web/ 基准。
  real=""
  if [ -f "$ROOT/$tok" ]; then
    real="$tok"
  elif [ -f "$ROOT/web/$tok" ]; then
    real="web/$tok"
  else
    echo "makefile-refs-check: $MAKEFILE 引用了不存在的脚本 '$tok'" >&2
    echo "  判据：Makefile 目标引用的脚本必须存在——fresh clone 上不存在 = 该门禁必红" >&2
    RC=1
    continue
  fi

  if ! git ls-files --error-unmatch -- "$real" >/dev/null 2>&1; then
    echo "makefile-refs-check: $MAKEFILE 引用的 '$real' 未被 git 跟踪" >&2
    echo "  判据：引用的脚本必须入库——否则 fresh clone 上该门禁必红（假绿：工作树有、clone 无）" >&2
    RC=1
    continue
  fi

  checked=$((checked + 1))
done

# --- 直接执行的脚本必须有可执行位（批次四百二十三）--------------------------
# 形态：Makefile / CI 里以 `./scripts/x.sh` **直接执行**（区别于 `bash scripts/x.sh`）
#   ⇒ 该文件在 git 里必须记为 100755，否则执行时 Permission denied。
#
# 真实踩中（2026-10-24）：`scripts/e2e-acceptance.sh` 在 git 里一直是 **100644**
#   （可读不可执行），而 `make e2e`（Makefile）与 CI 的 e2e 步骤**都直接执行它**
#   ⇒ 那一步不是「跑了红」，是**根本没跑成**（Permission denied）——
#   618 条断言的验收面长期从未在 CI 上生效。
#   ⚠️ 本地不易发现：用 `bash scripts/e2e-acceptance.sh` 就能跑（bash 只需可读），
#   只有「直接执行」这条路径才暴露 ⇒ 门禁必须查 **git 记录的 mode**，不是工作树权限。
CI_FILE=".gitea/workflows/ci.yml"
exec_targets="$(
  {
    sed -E 's/#.*$//' "$MAKEFILE"
    if [ -f "$CI_FILE" ]; then sed -E 's/#.*$//' "$CI_FILE"; fi
  } | grep -oE '\./scripts/[A-Za-z0-9_.-]+\.sh' | sed 's|^\./||' | sort -u || true
)"

exec_checked=0
for t in $exec_targets; do
  mode="$(git ls-files -s -- "$t" | awk 'NR==1{print $1}')"
  if [ -z "$mode" ]; then
    echo "makefile-refs-check: 直接执行的 '$t' 未被 git 跟踪（mode 无从判定）" >&2
    RC=1
    continue
  fi
  if [ "$mode" != "100755" ]; then
    echo "makefile-refs-check: 直接执行的 '$t' 在 git 里是 ${mode}（非 100755）——执行时 Permission denied" >&2
    echo "  判据：以 ./scripts/x.sh 形态直接执行的脚本必须可执行（修法：chmod +x 后 git add）" >&2
    RC=1
    continue
  fi
  exec_checked=$((exec_checked + 1))
done

if [ "$RC" = "0" ]; then
  echo "makefile-refs-check: 通过（$MAKEFILE 引用的 $checked 个非豁免脚本路径均存在且已入库；$exec_checked 个直接执行的脚本可执行位正确）"
fi
exit $RC
