#!/usr/bin/env bash
# 逐包覆盖率 ratchet 门禁（收 agent-harness v0.18.0 的「逐包覆盖率下限」判据，批次五百零六）。
#
# 为什么不是照搬上游的「每包 ≥70%」：本仓 internal 里约 45 个包低于 70%（2026-11-07 实测：
# model 17.1%、metrics 18.8%、service/im 40.6%…），照搬地板要写 45 条豁免——那正是本仓
# AGENTS.md 点名的「门禁空转三形态」之一（清单被掏空 / 豁免登记成常态）。
# 但「全局阈值」在本仓也有实弹教训：全局百分比涨 1 个点就能抵消一个包塌方（上游原文：
# 85.5% 全局曾同时掩盖 cmd/docsync 23.6% 与 sandbox 60.0%）。
# ⇒ 采用 ratchet：**冻结每包当前覆盖率，只判「不得比基线低 TOL 个点」**。新包另设下限。
#
# 判定面（每条独立可杀红）：
#   R1 基线内的包：实际 < 基线 − TOL ⇒ 红（单包塌方第一次就能被抓到）。
#   R2 基线外的包（新包）：实际 < NEW_PKG_FLOOR ⇒ 红（新代码不许一上来就没测试）。
#   R3 基线有记录但本次扫描无数据（包被删/改名/失去测试）⇒ 红，要求更新基线
#      ——否则基线会留下永不生效的幽灵条目，把 R1 一起带成空转。
#   R4 --update 只增不减：写回时若有条目**下降超过 TOL** 且未显式 --allow-drop ⇒ 拒绝
#      写回（基线是地板，随手一键抬高地板就等于关掉门禁）；TOL 之内的抖动不算下降，且
#      **不上抬地板**——否则每次更新都会把地板往下磨一点（internal/im 70.6↔70.2 实弹）。
#   R5 包**没有测试文件**且未声明            ⇒ 红。这条堵的是**观察面盲区**：无测试的包
#      不产生 profile 行，对我们的度量完全隐形（不是「0% 覆盖」而是「不适用」）——新包
#      整包不写测试，R1/R2 一声不吭。判据分不出「合理的零测试（夹具/装配/代码生成）」与
#      「漏写测试」，那就别假装分得出：**要求显式声明**（docs/PKGCOV_NO_TEST.txt）。
#   R6 声明了却已有测试（或包已不存在）      ⇒ 红。零测试声明同样「失效即拆」——否则它会
#      变成永久空条文（半年后没人记得它当初为什么留着）。
#
# 与上游 agent-harness/cmd/pkgcov 的关系（2026-11-07 核实）：R5/R6 与「[no statements]
# 不适用」两条观测量**借自上游**（其 issue #30 正是「零测试包对逐包下限隐形」）。但上游
# 执行体是 package main（不可导入），且它判的是**全局同一个下限 + 豁免清单**——本仓 45 个
# 包低于 70%，照搬要写 45 条豁免，而上游无法表达「逐包各自的地板」。故执行体保留本仓自研，
# 只借它的观测量，不复制它的阈值形态。
#
# ⚠️ 抖动处置纪律（批次五百零七实弹）：TOL 只吸收「加/删几行代码」带来的小数抖动，
# **不吸收跨运行抖动**。首次接入即抓到 internal/service/alert 同一份代码两次全量跑出
# 55.35% / 52.29%（Δ3.06 点）：根因是唯一覆盖 resolveLoser 的用例靠**真实并发竞争**才
# 走到那条路径，调度一变就整段不覆盖。正确处置=把该语义钉成不依赖调度的确定性路径
# （TestAlertTakeOverCrashedClaim 预置「占坑后在途」行；TestAlertResolveLoserAlreadySettled
# 直接对收口函数下断言），**不是**把 TOL 抬到 3 点——抬容差等于把这个包永久豁免出判据面，
# 而它真塌方时你正好看不见。
#
# 残留 1 条语句的固有抖动（≈0.3 点，落在 TOL 内故不假红）：alert_svc.go:154 的「并发败者
# dedupe」分支只在**真实竞争**且败者重查晚于 winner 回填时走到，没有确定性构造能复现
# ——pre-dedupe 若先看到 session_id 已回填就提前返回（走不到 claim），而让失败落在 claim
# 上又必然走接管（owned=true）。该包真塌方时丢的远不止这 1 条语句，判据面不受影响。
#
# 度量口径：coverage.out（由 make cover-gate 生成，作用域 ./internal/...）按包做
# **语句加权**汇总——与 `go test -cover` 的 coverage: N% 同源，但对同一份 profile 复算，
# 不额外跑一遍测试。
#
# 用法：scripts/check-pkg-coverage.sh [--update [--allow-drop]]
# 退出码：0=通过；1=有回退/新包不达标/幽灵条目（或更新被拒）；2=环境问题。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 2

PROFILE="${PKGCOV_PROFILE:-coverage.out}"
BASELINE="docs/pkgcov.baseline.tsv"
NOTEST_DECL="docs/PKGCOV_NO_TEST.txt" # 零测试包的显式声明（R5/R6）
TOL="1.0"            # 容差（百分点）：加一个分支、删几行死代码都会让小数抖一下
NEW_PKG_FLOOR="70"   # 新包下限（百分点）

MODE="check"
ALLOW_DROP=0
for a in "$@"; do
	case "$a" in
		--update) MODE="update" ;;
		--allow-drop) ALLOW_DROP=1 ;;
		-h|--help) sed -n "2,26p" "${BASH_SOURCE[0]}"; exit 0 ;;
		*) echo "pkgcov: 未知参数 $a" >&2; exit 2 ;;
	esac
done

[ -f "$PROFILE" ] || { echo "pkgcov: 找不到 $PROFILE —— 先跑 make cover-gate（本门禁消费它的产出，不重复跑测试）" >&2; exit 2; }

MODPATH="$(go list -m)"
[ -n "$MODPATH" ] || { echo "pkgcov: 取模块路径失败（go list -m 空）" >&2; exit 2; }

ACTUAL="$(mktemp -t bianque-pkgcov.XXXXXX)"
trap 'rm -f "$ACTUAL"' EXIT

# ── 判定面：按包语句加权汇总（相对化模块前缀，基线文件因此不绑模块路径）─────────
awk -v mod="$MODPATH" '
	NR == 1 { next }   # mode: set
	{
		split($1, a, ":")            # 形如 path/file.go:12.3,45.6
		f = a[1]
		sub(mod "/", "", f)          # 去掉模块前缀 ⇒ internal/xxx/yyy
		n = split(f, parts, "/")
		dir = parts[1]
		for (i = 2; i < n; i++) dir = dir "/" parts[i]
		tot[dir] += $2
		if ($3 + 0 > 0) cov[dir] += $2
		seen[dir] = 1
	}
	END {
		for (d in seen) if (tot[d] > 0) printf "%s\t%.1f\n", d, 100 * cov[d] / tot[d]
	}' "$PROFILE" | sort > "$ACTUAL"

[ -s "$ACTUAL" ] || { echo "pkgcov: $PROFILE 里没有可统计的包（profile 空？）" >&2; exit 2; }

if [ ! -f "$BASELINE" ]; then
	if [ "$MODE" = "update" ]; then
		echo "pkgcov: 基线不存在，按当前实测新建（${BASELINE}）"
	else
		echo "pkgcov: 找不到基线 $BASELINE —— 首次落地请跑 make pkgcov-baseline" >&2
		exit 2
	fi
fi

if [ "$MODE" = "update" ]; then
	NEW="$(mktemp -t bianque-pkgcov-new.XXXXXX)"
	{
		echo "# 逐包覆盖率基线（ratchet 地板）——由 scripts/check-pkg-coverage.sh --update 生成，勿手编。"
		echo "#"
		echo "# 语义：门禁要求每个包的覆盖率不低于本表数值 − 1.0 个点（容差在脚本里，见 TOL）。"
		echo "# 更新时机：覆盖率**提升**之后（新补测试）；或包被删/改名/合并之后（幽灵条目会让门禁失真）。"
		echo "# 退出条件：某个包补到 70% 以上时本表仍留着它 —— 这是账，但不是免死金牌：数值仍会被逐点盯。"
		echo "# 格式：<包路径>\\t<覆盖率百分比>"
		if [ ! -f "$BASELINE" ] || [ "$ALLOW_DROP" -eq 1 ]; then
			# 首次建基线，或已显式 --allow-drop（写回真实值，含下降项）。
			cat "$ACTUAL"
		else
			# TOL 之内的抖动**不上抬地板**：否则每次 make pkgcov-baseline 都会把地板往下磨
			# 一点（批次五百零六实弹：internal/im 70.6↔70.2、service/alert 55.4↔56.9，
			# 都是与改动无关的跑批抖动）。超过 TOL 的下降在上面已被拒（或经 --allow-drop 接受）。
			awk -F"\t" '
				FNR == NR { if ($1 !~ /^#/ && NF >= 2) base[$1] = $2; next }
				{
					a = $2 + 0
					if ($1 in base) { b = base[$1] + 0; if (a < b) a = b }
					printf "%s\t%.1f\n", $1, a
				}' "$BASELINE" "$ACTUAL"
		fi
	} > "$NEW"
	echo "pkgcov: 待写入 ${BASELINE}（$(grep -c . "$ACTUAL") 个包）"
	if [ -f "$BASELINE" ]; then
		DROPS="$(awk -F"\t" -v tol="$TOL" '
			FNR == NR { if ($1 !~ /^#/ && NF >= 2) base[$1] = $2; next }
			{ if (($1 in base) && $2 + 0 < base[$1] + 0 - tol) printf "  - %s: %.1f%% → %.1f%%\n", $1, base[$1], $2 }' \
			"$BASELINE" "$ACTUAL")"
		if [ -n "$DROPS" ]; then
			if [ "$ALLOW_DROP" -eq 0 ]; then
				echo "pkgcov: 拒绝写回——以下包覆盖率会**下降**（基线是地板，随手抬高就关掉了门禁）:"
				printf "%s\n" "$DROPS"
				echo "pkgcov: 确认是有意为之（删测试/搬代码）请加 --allow-drop 重跑；否则先补测试。"
				rm -f "$NEW"
				exit 1
			fi
			echo "pkgcov: --allow-drop 已被显式要求，写入下降项:"
			printf "%s\n" "$DROPS"
		fi
	fi
	mv "$NEW" "$BASELINE"
	echo "pkgcov: 基线已更新 → $BASELINE"
	exit 0
fi

# ── check 模式：R1/R2/R3 ────────────────────────────────────────────────
rc=0
awk -F"\t" -v tol="$TOL" -v floor="$NEW_PKG_FLOOR" '
	FNR == NR { if ($1 !~ /^#/ && NF >= 2) base[$1] = $2; next }
	{ act[$1] = $2; order[++n] = $1 }
	END {
		rc = 0
		for (i = 1; i <= n; i++) {
			p = order[i]; a = act[p]
			if (p in base) {
				b = base[p]
				if (a + 0 < b + 0 - tol) {
					printf "  - %s: %.1f%% 低于基线 %.1f%% − 容差 %s（回退 %.1f 点）\n", p, a, b, tol, b - a
					rc = 1
				}
			} else if (a + 0 < floor + 0) {
				printf "  + %s: %.1f%% 低于新包下限 %s%%（补测试，或确认后 make pkgcov-baseline 登记）\n", p, a, floor
				rc = 1
			}
		}
		for (p in base) if (!(p in act)) {
			printf "  ! %s: 基线有记录但本次无覆盖率数据（包被删/改名/失去测试）⇒ make pkgcov-baseline 更新\n", p
			rc = 1
		}
		exit rc
	}' "$BASELINE" "$ACTUAL"
rc=$?
if [ "$rc" -ne 0 ]; then
	echo "pkgcov: 逐包覆盖率 ratchet 未通过（见上；判据说明见脚本头注）"
	exit 1
fi

# ── R5/R6：零测试包的观察面（观测量借自上游 cmd/pkgcov，见头注）───────────────
# 判据分不出「合理的零测试」与「漏写测试」，故要求**显式声明**：声明必须带理由，
# 且声明失效（该包后来有了测试 / 包已不存在）即红——否则它会变成永久空条文。
ALL_PKGS="$(go list ./internal/... 2>/dev/null | sed "s|^${MODPATH}/||" | sort)"
TESTED="$(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./internal/... 2>/dev/null \
	| grep -v '^$' | sed "s|^${MODPATH}/||" | sort)"
[ -n "$ALL_PKGS" ] || { echo "pkgcov: go list 未列出任何内部包——R5 判据没跑起来" >&2; exit 2; }
NOTEST="$(comm -23 <(printf '%s\n' "$ALL_PKGS") <(printf '%s\n' "$TESTED"))"

DECL_PKGS="$(awk -F"\t" '!/^#/ && NF >= 1 && $1 != "" { print $1 }' "$NOTEST_DECL" 2>/dev/null | sort)"
DECL_N="$(printf '%s\n' "$DECL_PKGS" | grep -c . || true)"
DECL_BAD="$(awk -F"\t" '!/^#/ && $1 != "" && (NF < 2 || $2 !~ /[^ \t]/) { print $1 }' "$NOTEST_DECL" 2>/dev/null)"
UNDECLARED="$(comm -23 <(printf '%s\n' "$NOTEST") <(printf '%s\n' "$DECL_PKGS"))"
STALE_DECL="$(comm -13 <(printf '%s\n' "$NOTEST") <(printf '%s\n' "$DECL_PKGS"))"

if [ -n "$DECL_BAD" ]; then
	echo "pkgcov: 零测试声明缺理由（每条必须写「为什么不需要测试」）:"
	printf '%s\n' "$DECL_BAD" | sed 's/^/  ? /'
	rc=1
fi
if [ -n "$UNDECLARED" ]; then
	echo "pkgcov: 以下包没有任何测试文件且未声明（对逐包判据完全隐形）:"
	printf '%s\n' "$UNDECLARED" | sed 's/^/  + /'
	echo "pkgcov: 修法=补一个冒烟用例；确属夹具/装配层的，登记到 ${NOTEST_DECL} 并写清理由。"
	rc=1
fi
if [ -n "$STALE_DECL" ]; then
	echo "pkgcov: 以下零测试声明已失效（该包已有测试，或包已不存在）——声明该拆了:"
	printf '%s\n' "$STALE_DECL" | sed 's/^/  - /'
	rc=1
fi
if [ "$rc" -ne 0 ]; then
	echo "pkgcov: 逐包覆盖率 ratchet 未通过（见上；判据说明见脚本头注）"
	exit 1
fi

total="$(grep -c . "$ACTUAL")"
low="$(awk -F"\t" 'BEGIN { min = -1 } { v = $2 + 0; if (min < 0 || v < min) { min = v; p = $1 } } END { printf "%s %.1f%%", p, min }' "$ACTUAL")"
echo "pkgcov: 通过（${total} 个包，最低 ${low}；零测试声明 ${DECL_N} 条；判据=不得低于基线−${TOL} 点）"
exit 0
