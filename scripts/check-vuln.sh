#!/usr/bin/env bash
# 依赖漏洞门禁：govulncheck 的「代码可达」漏洞必须全部在 docs/VULN_ALLOWLIST.txt 登记。
#
# 为什么需要它（收 agent-harness v0.18.0 门禁清单里的 vuln 一条，批次五百零五）：本仓
# 此前完全没有漏洞扫描——Makefile / CI 里 vuln 零命中。第一次实跑（2026-11-07）就抓到
# 1 条本仓可达的漏洞（GO-2026-6911，mcp-go 未校验 Location 头）——不扫不等于没有。
#
# 判据（每条独立可杀红）：
#   J1 govulncheck 必须可执行——未安装时明确报错退出，绝不静默跳过
#      （门禁空转的经典形态：没装就跳过 ⇒ 表面绿、验收面根本没跑）。
#   J2 扫描失败（漏洞库拉不到 / 编译不过）必须非零退出——不许把「跑不动」当「没问题」。
#   J3 Symbol Results 里每个 GO ID 必须在 allowlist 有登记，否则红。
#      （只看 symbol 结果：模块级/导入级命中是依赖升级议题，不是本门禁的裁决对象。）
#   J4 豁免过期即红：allowlist 里的 ID 在本次扫描中不再出现 ⇒ 要求删掉该行。
#      否则豁免会变成永久免死金牌，下一个真漏洞借它过关。
#
# 退出码：0=全登记且无过期豁免；1=有未登记漏洞或过期豁免；2=环境/扫描失败。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 2

ALLOW_FILE="docs/VULN_ALLOWLIST.txt"
OUT="$(mktemp -t bianque-vuln.XXXXXX)"
cleanup() { rm -f "$OUT"; }
trap cleanup EXIT

# ── J1 安装面 ────────────────────────────────────────────────────────────
if ! command -v govulncheck >/dev/null 2>&1; then
	echo "vuln: govulncheck 未安装：go install golang.org/x/vuln/cmd/govulncheck@latest" >&2
	exit 2
fi
[ -f "$ALLOW_FILE" ] || { echo "vuln: 找不到 ${ALLOW_FILE}（判据面缺失）" >&2; exit 2; }

# ── J2 扫描面（CGO_ENABLED=0：本仓构建恒免 CGO，见 AGENTS.md）─────────────
CGO_ENABLED=0 govulncheck ./... >"$OUT" 2>&1
rc=$?
# govulncheck 退出码：0=无命中，3=有命中，其余=扫描失败。有命中不等于门禁失败——
# 是否放行由 allowlist 裁决，故 0/3 都继续，其余一律当环境失败（不许静默当作干净）。
if [ "$rc" -ne 0 ] && [ "$rc" -ne 3 ]; then
	echo "vuln: govulncheck 扫描失败（exit=${rc}）:" >&2
	sed -n "1,40p" "$OUT" >&2
	exit 2
fi

# ── 判定面：只取 Symbol Results 段（代码可达）──────────────────────────────
found="$(awk '/^=== Symbol Results ===/ { inb = 1; next }
	inb && /^=== / { inb = 0 }
	inb { print }' "$OUT" | grep -oE "Vulnerability #[0-9]+: (GO-[0-9]{4}-[0-9]+)" | grep -oE "GO-[0-9]{4}-[0-9]+" | sort -u)"
allowed="$(grep -vE '^[[:space:]]*(#|$)' "$ALLOW_FILE" | awk '{print $1}' | sort -u)"

RC=0
# J3 未登记的可达漏洞
unregistered="$(comm -23 <(printf "%s\n" "$found" | grep -v "^$") <(printf "%s\n" "$allowed" | grep -v "^$"))"
if [ -n "$unregistered" ]; then
	echo "vuln: 存在未登记的代码可达漏洞（逐条评估：升级/改实现，或写进 $ALLOW_FILE 并给拆除条件）:"
	printf "%s\n" "$unregistered" | sed "s/^/  - /"
	RC=1
fi

# J4 过期豁免
stale="$(comm -13 <(printf "%s\n" "$found" | grep -v "^$") <(printf "%s\n" "$allowed" | grep -v "^$"))"
if [ -n "$stale" ]; then
	echo "vuln: 以下豁免已过期（最近一次扫描中不再出现）——豁免失效即删，别留免死金牌:"
	printf "%s\n" "$stale" | sed "s/^/  - /"
	RC=1
fi

if [ "$RC" -eq 0 ]; then
	n=0
	[ -n "$found" ] && n="$(printf "%s\n" "$found" | grep -c .)"
	echo "vuln: 通过（代码可达漏洞 $n 条，全部已登记并有拆除条件）"
fi
exit "$RC"
