#!/usr/bin/env bash
# CI 门禁面一致性门禁：CI 声明的判据面 ≡ Makefile 聚合目标声明的判据面。
#
# 背景（2026-10-24 实弹，批次四百二十三）：
#   仓内有两道聚合目标（check / verify），彼此**互为盲区**——check 有
#   race/cover-gate/tenant-check/guard-check/probe-check/config-*，却无
#   architecture-check/web-test；verify 反之。而 CI（.gitea/workflows/ci.yml）
#   又**只跑自己手搓的 6 步**（gofmt/vet/lint/test/coverage/e2e），
#   仓内 20 道门禁**一个都不进 CI**。
#   ⇒ 「本地跑的那套」与「CI 跑的那套」从来不是同一套，且这个分叉**没有任何
#     机制让二者对齐**——门禁恒红可以长期无人知。
#     实测实例：makefile-refs-check 从 070d0eea（2026-10-22）起**红了 37 个
#     提交**无人知（本地无人跑全量 check，CI 又不跑它）。
#
# 修法：门禁清单的**单一事实源 = Makefile 的 ci-verify 依赖行**；
#   本地提交前 = make verify（= ci-verify + lint）；CI = make ci-verify
#   + golangci-lint action。本门禁负责机械拦住「再次分叉」。
#
# 判据（每条独立可杀红；门禁的第一次实跑必须是红的，否则不知道它有没有判据面）：
#   J1 CI 必须调用 `make ci-verify`——清单的执行体在 CI 里存在。
#   J2 CI 里每个 `make <target>` 的 <target> 必须在 Makefile 里有同名目标
#      （防 typo：ci-verifiy 之类会让 CI 静默跑空）。
#   J3 CI 里不得**直接调用**仓内脚本（./scripts/*.sh）——必须经由 make 目标，
#      否则本地与 CI 走的是两条不同的执行路径（手搓副本 = 分叉）。
#   J4 CI 里不得有「静默跳过」形态（::warning:: + 跳过）——门禁空转的经典形态：
#      CI 表面绿而验收面根本没跑。
#   J5 Makefile 的 verify 目标必须依赖 ci-verify——本地提交前口径不许与 CI 漂移。
#   J6 ci-verify 的每个依赖必须在 Makefile 里有定义，且**依赖数 ≥ 10**
#      （清单被掏空 ⇒ 门禁空转；下限随门禁增长上调）。
#   J7 ci-verify 含 web-test/web-lint 时，CI 必须安装前端依赖（node_modules）
#      ——否则 CI 上前端门禁必红或被跳过。
#
# 退出码：0=一致；1=存在分叉（逐条列出）。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

MAKEFILE="Makefile"
CI_FILE=".gitea/workflows/ci.yml"
MIN_CI_GATES=10

[ -f "$MAKEFILE" ] || { echo "ci-gate-parity: 找不到 ${MAKEFILE}" >&2; exit 1; }
[ -f "$CI_FILE" ] || { echo "ci-gate-parity: 找不到 ${CI_FILE}" >&2; exit 1; }

RC=0
fail() { echo "ci-gate-parity: $*" >&2; RC=1; }

# --- Makefile 目标集（共用解析源：scripts/lib/makefile-targets.sh）-----------
# 解析口径与 check-ci-modes.sh 共用一份——两个门禁各写一份 awk = 两个真相源 = 必然漂。
# shellcheck source=scripts/lib/makefile-targets.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib/makefile-targets.sh"

make_targets="$(printf '%s\n' "$(makefile_targets_raw)" | cut -f1 | sort -u)"

# --- ci-verify 的依赖集（跨行续行；去掉行尾 ## 注释）-----------------------
ci_verify_deps="$(makefile_target_deps ci-verify | tr '\n' ' ')"

# --- 有效门禁集：ci-verify 经「门禁面」展开后的门禁（不含面本身）-----------
# 批次五百四十八：ci-verify 现按门禁面聚合（直接依赖数 = 面数，不是门禁数），
# 直接数依赖会把 28 道门禁数成 4 个面 ⇒ 必须展开成有效门禁集再比下限。
ci_verify_effective="$(makefile_closure_targets ci-verify | tr '\n' ' ')"
ci_verify_count="$(printf '%s\n' "$ci_verify_effective" | tr ' ' '\n' | grep -c . || true)"

# --- CI 文件正文（剥离行内与整行注释；注释里的路径不算声明）----------------
ci_body="$(sed -E 's/#.*$//' "$CI_FILE")"
ci_make_targets="$(printf '%s\n' "$ci_body" \
	| grep -oE '(^|[;&|(]|\s)make[ \t]+[a-zA-Z0-9_.-]+' \
	| grep -oE '[a-zA-Z0-9_.-]+$' | sort -u)"

# --- J1：CI 必须调 make ci-verify ------------------------------------------
if ! printf '%s\n' "$ci_make_targets" | grep -qx "ci-verify"; then
	fail "CI 未调用 \`make ci-verify\`（当前 CI 调用的 make 目标：$(printf '%s' "$ci_make_targets" | tr '\n' ' ' || true)）"
	fail "  判据：门禁清单的执行体必须在 CI 里存在——手搓副本 = 分叉"
fi

# --- J2：CI 里每个 make 目标必须在 Makefile 里有定义 ------------------------
for t in $ci_make_targets; do
	if ! printf '%s\n' "$make_targets" | grep -qx "$t"; then
		fail "CI 调用了 \`make ${t}\`，但 Makefile 里没有同名目标（typo？CI 会静默跑空）"
	fi
done

# --- J3：CI 不得直接调用仓内脚本 --------------------------------------------
direct_scripts="$(printf '%s\n' "$ci_body" | grep -oE '\./scripts/[A-Za-z0-9_.-]+\.sh' | sort -u || true)"
if [ -n "$direct_scripts" ]; then
	for s in $direct_scripts; do
		fail "CI 直接调用了仓内脚本 ${s} —— 必须经由 make 目标（本地与 CI 才走同一条路径）"
	done
fi

# --- J4：CI 不得有「静默跳过」形态 -------------------------------------------
skip_lines="$(printf '%s\n' "$ci_body" | grep -E '::warning::' | grep -E '跳过|skip|SKIP' || true)"
if [ -n "$skip_lines" ]; then
	fail "CI 里存在「静默跳过」形态（::warning:: + 跳过）——门禁空转的经典形态："
	printf '%s\n' "$skip_lines" | sed 's/^/    /' >&2
fi

# --- J5：verify 必须依赖 ci-verify ------------------------------------------
verify_line="$(grep -E '^verify:' "$MAKEFILE" | head -1 || true)"
if ! printf '%s' "$verify_line" | grep -q "ci-verify"; then
	fail "Makefile 的 verify 目标未依赖 ci-verify（本地提交前口径与 CI 漂移）"
fi

# --- J6：ci-verify 的**有效门禁集**自洽且未被掏空 ---------------------------
if [ "$ci_verify_count" -lt "$MIN_CI_GATES" ]; then
	fail "ci-verify 展开后的有效门禁只有 ${ci_verify_count} 道（下限 ${MIN_CI_GATES}）——清单被掏空 = 门禁空转"
fi
for d in $ci_verify_deps $ci_verify_effective; do
	if ! printf '%s\n' "$make_targets" | grep -qx "$d"; then
		fail "ci-verify 依赖了 Makefile 里不存在的目标：${d}"
	fi
done

# --- J7：含前端门禁时 CI 必须装前端依赖 -------------------------------------
if printf '%s\n' "$ci_verify_deps" | grep -qxE 'web-test|web-lint'; then
	if ! printf '%s\n' "$ci_body" | grep -qE 'pnpm[ \t]+install'; then
		fail "ci-verify 含前端门禁（web-test/web-lint），但 CI 里没有 \`pnpm install\` —— 前端门禁在 CI 上必红或被跳过"
	fi
fi

if [ "$RC" -ne 0 ]; then
	echo "ci-gate-parity: 不一致（CI 声明面 ≠ Makefile 聚合面）" >&2
	exit 1
fi
echo "ci-gate-parity: 通过（CI 调用的门禁面与 Makefile 聚合面一致；ci-verify 展开后 ${ci_verify_count} 道门禁）"
exit 0
