#!/usr/bin/env bash
# scheduler 包边界门禁：簇子包不得 import scheduler 根包（根包是宿主门面）。
#
# 背景（2026-10-20 实弹，internal/engine/scheduler 拆包批次）：
#   scheduler 原为 24k 行单包，god object 已按职责分解成 14 个「簇」，
#   但同包意味着任何簇都能摸到任何簇的私有成员——「高内聚低耦合」只是注释，
#   不是约束。本门禁把「簇不得回指宿主门面」变成**可执行事实**。
#
# 为什么用脚本而不是 archcheck 的 scope 段：
#   archcheck 的 include 是**文件名**模式（filepath.Match 匹配 name），
#   scope/scope_exclude 是**目录前缀**语义——两者都表达不了
#   「internal/engine/scheduler 下、但不在该目录本层」。而这条规则的判据
#   恰恰是「在子目录里」：根包目录下的**外部测试包**（package scheduler_test）
#   import 根包是 Go 合法形态（测被测包就得 import 它），不该被拦。
#   写成 archcheck 规则会误红 10 个合法外部测试（实测），或者把根包外部测试
#   一并豁免——那等于把规则降级成「没人看它红」。
#   路径感知的判据只能由脚本给。
#
# 判据：
#   - 子目录 = internal/engine/scheduler 下的一级子目录（簇包）；
#   - 违例形态 = 该子目录下的 .go 文件 import 了**恰好** scheduler 根包
#     （路径末尾即止；scheduler/xxx 是子包间互引，允许）；
#   - 测试文件同样判定：子包测试 import 根包 = 测试二进制成环。
#
# 退出码：0=通过；1=有子包 import 根包（逐条打印 文件:行 + 引用）。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

PKG_DIR="internal/engine/scheduler"
ROOT_IMPORT="git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"

[ -d "$PKG_DIR" ] || { echo "scheduler-pkg-check: 找不到 $PKG_DIR" >&2; exit 1; }

RC=0

# 一级子目录清单（簇包）。testdata 不含 go 文件，自然不参与。
for dir in "$PKG_DIR"/*/; do
  [ -d "$dir" ] || continue
  sub="$(basename "$dir")"
  [ "$sub" = "testdata" ] && continue
  # 该子目录下所有 .go 文件里 import 根包的行。
  # 判据：import 路径**恰好**是根包（$ 收边界），子包间互引（scheduler/xxx）不算。
  hits="$(grep -rnE "\"${ROOT_IMPORT}\"" "$dir" --include='*.go' 2>/dev/null | grep -vE "\"${ROOT_IMPORT}/[a-z]+")"
  if [ -n "$hits" ]; then
    while IFS= read -r line; do
      echo "scheduler-pkg-check: 簇子包 $sub 不得 import scheduler 根包（根包是门面）: $line" >&2
      RC=1
    done <<< "$hits"
  fi
done

# 契约包必须是 leaf：不得 import 任何兄弟子包（跨簇能力面只在契约包声明）。
#
# 例外（2026-10-21 实弹，批次三百七十三）：契约包的**外部测试包**
# （package contract_test）import 契约包自身是 Go 合法形态——测被测包就得 import 它。
# 原判据把「恰好自引用」也算成「import 兄弟子包」⇒ **假红**（假红是门禁头号死法：
# 团队会开始绕它，绕过的门禁等于没有门禁）。仓内先例：scheduler/intent 的 4 个
# 外部测试包同样 import 自身（第一条判据对根包已有同款说明，见本文件头部）。
# 豁免**精确到恰好自引用**（`.../scheduler/contract"`）：兄弟子包与子子包仍受检。
CONTRACT_DIR="$PKG_DIR/contract"
if [ -d "$CONTRACT_DIR" ]; then
  hits="$(grep -rnE "\"${ROOT_IMPORT}/[a-z]+(/|\")" "$CONTRACT_DIR" --include='*.go' 2>/dev/null \
    | grep -vE "\"${ROOT_IMPORT}/contract\"")"
  if [ -n "$hits" ]; then
    while IFS= read -r line; do
      echo "scheduler-pkg-check: 契约包必须是 leaf（不得 import 兄弟子包）: $line" >&2
      RC=1
    done <<< "$hits"
  fi
fi

if [ "$RC" -ne 0 ]; then
  echo "scheduler-pkg-check: 簇包边界被打破" >&2
  exit 1
fi
echo "scheduler-pkg-check: 通过（簇子包零回指根包；契约包 leaf）"
exit 0
