#!/usr/bin/env bash
#
# check-doctor-env.sh —— 门禁：`make doctor` 的「运行期解析」不变量。
#
# 钉住哪条不变量（2026-10-20 实弹出的假红）：
#   `make doctor` 的配置自检段跑 `go run ./tools/doctor`，它按**环境变量**展开
#   ${BQ_TOOLS_BIN}（tools/doctor/main.go 的 os.ExpandEnv）；而运行期真实展开
#   发生在 internal/conf/config_mcp.go，`make run` 会把该变量注入进程环境
#   （Makefile: `BQ_TOOLS_BIN='$(BQ_TOOLS_BIN)' go run .`）。
#   若 doctor 不按运行期语义解析（`${BQ_TOOLS_BIN:-<Makefile 默认值>}` 再 export），
#   标准路径下 doctor 会报「7 个 enabled server 会被剔除」——**假红**
#   （实测：`make run` 完全正常，而 README 快速开始第一条命令就撞红）。
#
# 为什么用桩而不是真跑 go：
#   真跑要编译 ./cmd/tool，慢且依赖本机模块缓存；本门禁要的只是
#   「子进程看到的 BQ_TOOLS_BIN 是不是运行期解析后的值」这一条——
#   用桩记录自己看到的环境即可，**hermetic**（不依赖 tools/dist 产物、不依赖网络、
#   不受本机有没有编译过影响）。
#
# 判据（两条都要绿）：
#   A) 未导出 BQ_TOOLS_BIN 时，doctor 传给子进程的值 = 传入的默认路径（Makefile 默认值口径）；
#   B) 已导出 BQ_TOOLS_BIN 时，**环境变量优先**（与 `make run` 的 `?=` 语义同源）。
#
# 变异验证（改门禁或改 doctor 时手工跑一遍，见台账 §8.23）：
#   把 doctor.sh 里的 `export BQ_TOOLS_BIN="$EFFECTIVE_BIN"` 去掉 → 本门禁必须红。
set -u

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO_ROOT" || exit 2

WORK="$(mktemp -d "${TMPDIR:-/tmp}/bianque-doctor-env.XXXXXX")" || exit 2
trap 'rm -rf "$WORK"' EXIT

fail() {
	printf '✗ 失败  %s\n' "$1"
	printf '      （桩日志：%s）\n' "$WORK/env.log"
	exit 1
}

# 桩 1：假工具面二进制（doctor 的「工具面二进制」项会真跑它的 version 子命令）
FAKE_TOOLS="$WORK/fake-tools"
cat >"$FAKE_TOOLS" <<'EOF'
#!/usr/bin/env bash
echo "fake-tools v0 (${1:-})"
EOF
chmod +x "$FAKE_TOOLS" || exit 2

# 桩 2：假 go 命令（doctor 通过 DOCTOR_GO 注入；记录子进程看到的环境）
STUB_GO="$WORK/stub-go"
LOG="$WORK/env.log"
cat >"$STUB_GO" <<EOF
#!/usr/bin/env bash
printf 'BQ_TOOLS_BIN=%s\n' "\${BQ_TOOLS_BIN:-<unset>}" >>"$LOG"
echo "DOCTOR-RESULT: ok"
EOF
chmod +x "$STUB_GO" || exit 2

# assert_child_sees <期望值> <用例名>：跑一次 doctor，验子进程看到的环境全等于期望值
assert_child_sees() {
	local want="$1" case_name="$2"
	: >"$LOG"
	if ! env -u BQ_TOOLS_BIN DOCTOR_GO="$STUB_GO" \
		"$REPO_ROOT/scripts/doctor.sh" "$FAKE_TOOLS" >"$WORK/out-${case_name}.txt" 2>&1; then
		sed 's/^/      /' "$WORK/out-${case_name}.txt" | tail -20
		fail "用例「${case_name}」：doctor 退出码非零（预期 0）"
	fi
	[ -s "$LOG" ] || fail "用例「${case_name}」：桩一次都没被调用（doctor 没走到 go 调用面）"
	local bad
	bad="$(grep -v -x "BQ_TOOLS_BIN=$want" "$LOG" || true)"
	if [ -n "$bad" ]; then
		printf '%s\n' "$bad" | sed 's/^/      /'
		fail "用例「${case_name}」：子进程看到的 BQ_TOOLS_BIN 不是 $want"
	fi
	printf '  ✓ %s：子进程看到的 BQ_TOOLS_BIN=%s（%s 次调用全一致）\n' \
		"$case_name" "$want" "$(wc -l <"$LOG" | tr -d ' ')"
}

# 用例 A：未导出 → 走 Makefile 默认值口径（= 传入的路径）
assert_child_sees "$FAKE_TOOLS" "未导出时回退默认值"

# 用例 B：已导出 → 环境变量优先（与 `make run` 的 ?= 语义同源）
OTHER_TOOLS="$WORK/other-tools"
cp "$FAKE_TOOLS" "$OTHER_TOOLS"
: >"$LOG"
if ! BQ_TOOLS_BIN="$OTHER_TOOLS" DOCTOR_GO="$STUB_GO" \
	"$REPO_ROOT/scripts/doctor.sh" "$FAKE_TOOLS" >"$WORK/out-env-wins.txt" 2>&1; then
	sed 's/^/      /' "$WORK/out-env-wins.txt" | tail -20
	fail "用例「已导出时环境变量优先」：doctor 退出码非零（预期 0）"
fi
bad="$(grep -v -x "BQ_TOOLS_BIN=$OTHER_TOOLS" "$LOG" || true)"
if [ -n "$bad" ]; then
	printf '%s\n' "$bad" | sed 's/^/      /'
	fail "用例「已导出时环境变量优先」：子进程看到的 BQ_TOOLS_BIN 不是 $OTHER_TOOLS"
fi
printf '  ✓ 已导出时环境变量优先：子进程看到的 BQ_TOOLS_BIN=%s（%s 次调用全一致）\n' \
	"$OTHER_TOOLS" "$(wc -l <"$LOG" | tr -d ' ')"

printf '  ✓ doctor 运行期解析门禁通过\n'
exit 0
