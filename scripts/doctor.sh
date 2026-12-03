#!/usr/bin/env bash
#
# doctor.sh —— 「make doctor」的实现：把散落在多个命令里的排障能力收成一个词。
#
# 为什么单独一个脚本而不是全塞 Makefile：一次自检要「跑完所有项再汇总」「单项输出截断」
# 「失败项给可复制的下一步」「末尾非零退出」——这些是控制流，Make 的配方行写不划算。
#
# 约定（改动前先读）：
#   1) 单项失败不中断整轮：所有检查跑完再汇总（用户要一次性看全貌，不是撞到第一个问题就停）；
#   2) 每项检查一行结论：✓ 通过 / ✗ 失败 / ○ 跳过（跳过附原因），细节缩进在结论下一层；
#   3) 细节输出截断到 DOCTOR_MAX_LINES 行（默认 20），超出注明「已截断」；
#   4) 失败项必须给「下一步」（可直接复制的命令），不只说「失败」；
#   5) 有失败项 → 退出码非零（CI 门禁可用）；全通过 → 0。
#
# 用法：make doctor（脚本也可单独跑：./scripts/doctor.sh [工具面二进制路径]）
# 环境变量：DOCTOR_ENV（配置环境名，缺省 local）/ DOCTOR_MAX_LINES（输出行数上限）/ DOCTOR_GO（go 命令）
set -u

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO_ROOT" || exit 2

TOOLS_BIN="${1:-$REPO_ROOT/tools/dist/bianque-tools}"
CONFIG_ENV="${DOCTOR_ENV:-local}"
MAX_LINES="${DOCTOR_MAX_LINES:-20}"
GO_BIN="${DOCTOR_GO:-go}"

# ── 工具面路径的运行期解析（本脚本唯一的解析口径） ─────────────────────────────
#
# 为什么需要这一段（2026-10-20 实弹）：`make run` 会把 BQ_TOOLS_BIN 注入进程环境
# （Makefile: BQ_TOOLS_BIN ?= $(CURDIR)/tools/dist/bianque-tools；run 目标
# `BQ_TOOLS_BIN='$(BQ_TOOLS_BIN)' go run .`），而配置里的 ["${BQ_TOOLS_BIN}", …]
# 是在**运行期**按环境变量展开的（internal/conf/config_mcp.go:191）。
# 本脚本原先把路径当 argv 传（TOOLS_BIN），但**没有 export**，于是配置自检里
# `go run ./tools/doctor` 的 os.ExpandEnv 展开为空 → 报「7 个 server 会被剔除」。
# 那是**假红**：标准路径 `make run` 完全正常，README 快速开始第一条命令就撞红。
#
# 解析规则必须与 `make run` 逐字同源：**环境变量优先，缺省回退 Makefile 默认值**。
ORIG_ENV_BIN="${BQ_TOOLS_BIN:-}"          # 用户到底 export 了没（如实展示用）
EFFECTIVE_BIN="${BQ_TOOLS_BIN:-$TOOLS_BIN}" # 运行期真正展开出来的值
export BQ_TOOLS_BIN="$EFFECTIVE_BIN"      # 让配置自检按运行期语义展开

PASSED=0
FAILED=0
SKIPPED=0
FAILED_LIST=""

WORK="$(mktemp -d "${TMPDIR:-/tmp}/bianque-doctor.XXXXXX")" || exit 2
trap 'rm -rf "$WORK"' EXIT

if command -v "$GO_BIN" >/dev/null 2>&1; then
	HAVE_GO=1
else
	HAVE_GO=0
fi

# ── 展示层小工具 ──────────────────────────────────────────────────────────────

# verdict 出结论行（每项检查一行）。state ∈ {pass,fail,skip}
verdict() {
	local state="$1" title="$2" detail="$3"
	case "$state" in
	pass)
		PASSED=$((PASSED + 1))
		printf '  ✓ 通过  %s：%s\n' "$title" "$detail"
		;;
	fail)
		FAILED=$((FAILED + 1))
		FAILED_LIST="${FAILED_LIST}  - ${title}\n"
		printf '  ✗ 失败  %s：%s\n' "$title" "$detail"
		;;
	skip)
		SKIPPED=$((SKIPPED + 1))
		printf '  ○ 跳过  %s：%s\n' "$title" "$detail"
		;;
	esac
}

# detail_block 打印检查输出（缩进一层；超长截断并注明）
detail_block() {
	local f="$1" total
	[ -s "$f" ] || return 0
	total=$(wc -l < "$f" | tr -d ' ')
	if [ "$total" -le "$MAX_LINES" ]; then
		sed 's/^/      /' "$f"
	else
		head -n "$MAX_LINES" "$f" | sed 's/^/      /'
		printf '      … 已截断（共 %s 行，仅显示前 %s 行）\n' "$total" "$MAX_LINES"
	fi
}

# next_steps 打印可复制的下一步命令
next_steps() {
	local s
	[ "$#" -gt 0 ] || return 0
	printf '      下一步：\n'
	for s in "$@"; do
		printf '        %s\n' "$s"
	done
}

# run_capture 执行命令并落盘（滤掉 go run 对子进程非零退出码打的 "exit status N" 噪音）；
# 返回被调命令的退出码
run_capture() {
	local out="$1" raw="$1.raw" rc=0
	shift
	"$@" >"$raw" 2>&1 || rc=$?
	grep -v '^exit status ' "$raw" >"$out" 2>/dev/null
	rm -f "$raw"
	return $rc
}

# summary_line 取结论行（pick=first|last）；检查项的输出首尾行才是结论，中间是清单
summary_line() {
	local f="$1" pick="$2" line
	if [ "$pick" = "last" ]; then
		line="$(grep -v '^[[:space:]]*$' "$f" | tail -1)"
	else
		line="$(grep -v '^[[:space:]]*$' "$f" | head -1)"
	fi
	# 结论行可能自带符号（工具自己打的 ✓/✅），去掉避免与本脚本的符号叠一起
	printf '%s' "$line" | sed 's/^[✓✅✔️✗○ ]*//'
}

# ── 检查项 ───────────────────────────────────────────────────────────────────

# 1) 工具面二进制可用性（头号易用性坑：etc 里 7 个 MCP server 都写 ["${BQ_TOOLS_BIN}", …]，
#    该变量没导出 → 展开为空 → server 整体被剔除 → 首次诊断的每项证据都写「工具不可用」）
check_tools_bin() {
	local title="工具面二进制"
	local out="$WORK/tools-bin.txt"
	local env_bin="$ORIG_ENV_BIN"
	local reason=""

	{
		echo "产物路径（Makefile BQ_TOOLS_BIN）：$TOOLS_BIN"
		echo "环境变量 BQ_TOOLS_BIN：${env_bin:-<未导出>}"
		echo "本次自检按运行期解析：${EFFECTIVE_BIN}"
	} >"$out"

	# 判据落在**运行期真正展开出来的值**上（环境变量优先，缺省回退 Makefile 默认值）——
	# 与 `make run` 的注入规则同源，不是「argv 传进来什么就信什么」。
	if [ ! -e "$EFFECTIVE_BIN" ]; then
		reason="产物不存在：$EFFECTIVE_BIN"
	elif [ ! -x "$EFFECTIVE_BIN" ]; then
		reason="产物存在但不可执行：$EFFECTIVE_BIN"
	fi

	if [ -n "$reason" ]; then
		verdict fail "$title" "$reason"
		next_steps \
			"make tools-dist" \
			"make tools-cross    # 交叉产物：darwin-arm64 / linux-amd64 / linux-arm64"
		detail_block "$out"
		return
	fi

	# 存在 ≠ 能跑：真跑一次 version 子命令
	local verout rc=0 ver
	verout="$("$EFFECTIVE_BIN" version 2>&1)" || rc=$?
	ver="$(printf '%s\n' "$verout" | head -1)"
	if [ "$rc" -ne 0 ]; then
		verdict fail "$title" "产物存在但跑不起来：$EFFECTIVE_BIN version 退出码 ${rc}"
		next_steps "make tools-dist    # 重新构建产物"
		detail_block "$out"
		return
	fi
	verdict pass "$title" "存在且可执行（${ver}）"
	detail_block "$out"
	if [ -z "$env_bin" ]; then
		printf '      提示：BQ_TOOLS_BIN 未导出——用 make run 启动会自动注入；\n'
		printf '            直接跑 bin/bianque 则必须先 export BQ_TOOLS_BIN=%s/tools/dist/bianque-tools\n' "${PWD}"
	fi
}

# 2)/3)/4) 工具面子命令检查
#    $1=标题 $2=子命令 $3=结论行取法(first|last) $4=失败时的下一步 $5..=子命令参数
check_tool_sub() {
	local title="$1" sub="$2" pick="$3" hint="$4"
	shift 4
	local out="$WORK/tool-$sub.txt"
	local rc=0

	if [ "$HAVE_GO" -eq 0 ]; then
		verdict skip "$title" "未找到 go 命令（装 Go 1.27+ 后重跑 make doctor）"
		return
	fi

	run_capture "$out" "$GO_BIN" run ./cmd/tool "$sub" "$@" || rc=$?

	if grep -q '未知子命令' "$out"; then
		verdict skip "$title" "工具面没有 $sub 子命令（本次跳过）"
		detail_block "$out"
		return
	fi
	if [ "$rc" -eq 0 ]; then
		local summary
		summary="$(summary_line "$out" "$pick")"
		verdict pass "$title" "$summary"
		detail_block "$out"
		return
	fi
	verdict fail "$title" "退出码 $rc"
	next_steps "$hint"
	detail_block "$out"
}

# 5) 配置自检（关键项齐备性 + MCP command 展开语义复现）
check_config() {
	local title="配置自检"
	local out="$WORK/config.txt"
	local marker rc=0

	if [ "$HAVE_GO" -eq 0 ]; then
		verdict skip "$title" "未找到 go 命令（配置自检依赖 go run ./tools/doctor）"
		return
	fi
	if [ ! -f "etc/config-${CONFIG_ENV}.yaml" ]; then
		verdict skip "$title" "etc/config-${CONFIG_ENV}.yaml 不存在（用 DOCTOR_ENV=<环境名> 指定）"
		return
	fi

	run_capture "$out" "$GO_BIN" run ./tools/doctor || rc=$?
	marker="$(grep -o 'DOCTOR-RESULT: [a-z-]*' "$out" | tail -1)"

	case "$marker" in
	"DOCTOR-RESULT: ok")
		verdict pass "$title" "etc/config-${CONFIG_ENV}.yaml 关键项齐备"
		detail_block "$out"
		;;
	"DOCTOR-RESULT: problems"*)
		verdict fail "$title" "etc/config-${CONFIG_ENV}.yaml 有未配齐/未展开的项"
		detail_block "$out"
		;;
	*)
		verdict skip "$title" "配置自检未能执行（go run ./tools/doctor 失败，退出码 ${rc}）"
		detail_block "$out"
		;;
	esac
}

# ── 主流程 ───────────────────────────────────────────────────────────────────

printf '════════════════════════════════════════════════════════════════\n'
printf ' 扁鹊平台自检（make doctor）\n'
printf ' 仓库：%s\n' "$REPO_ROOT"
printf ' 配置环境：%s（etc/config-%s.yaml）\n' "$CONFIG_ENV" "$CONFIG_ENV"
printf ' 时间：%s\n' "$(date '+%Y-%m-%d %H:%M:%S %Z')"
printf '════════════════════════════════════════════════════════════════\n'
printf '\n'

check_tools_bin
check_tool_sub "领域包静态校验" "pack-lint" first "make pack-lint    # 同一份实现，看完整清单"
check_tool_sub "架构治理门禁" "archcheck" last "go run ./cmd/tool archcheck --report    # 超长清单/违规明细"
check_tool_sub "IDL→前端类型漂移" "ts-gen" first "make ts-gen    # 重新生成前端兄弟仓 src/types/api（批六四六拆仓：../bianque-frontend），再跑本项" --check
check_config

printf '\n'
if [ "$FAILED" -gt 0 ]; then
	printf '问题项：\n'
	printf '%b' "$FAILED_LIST"
	printf '修完再跑一次：make doctor\n'
	printf '总判定：发现 %d 项问题（通过 %d，跳过 %d）\n' "$FAILED" "$PASSED" "$SKIPPED"
	exit 1
fi
printf '总判定：诊断通过（通过 %d，跳过 %d）\n' "$PASSED" "$SKIPPED"
exit 0
