#!/usr/bin/env bash
# 前端全量测试执行入口（批次五百五十六收官实弹：后台任务「前端全量测试（后台）」的病根修复）。
#
# ── 病根（2026-11-11 实弹取证，非推测）──
# 那次后台跑前端全量（命令 pnpm test 2>&1 | tail -25，900s 上限）**超时被杀**，
# 只留下 59 字节「超时」信息、零诊断。同一次 run_code 里并发跑的前台
# go build ./... **同样 600s 超时** ⇒ 两个**互相独立**的重任务在同一分钟里
# 同时被拖爆 ⇒ 病根不是「套件慢」、也不是「vitest 挂死」，而是**机器被并发榨干**
# （本机 10 核；同刻另有会话在跑 go build，自己又同时起了 vitest + go 构建）。
# 而「超时报不出问题」还有第二个病根：管道 tail -25 把输出**缓冲吞掉**，
# 进程被 kill 时管道另一端一起没了 ⇒ 超时=零线索，只能重跑猜。
#
# ── 本脚本钉死三件事 ──
#   ① **输出永远落文件**（verbose reporter ⇒ 逐条含文件路径）：进程被杀也留证据，
#      事后能一眼看出「最后完成到哪个文件」。
#   ② **超时看门狗**：超过预算未结束 ⇒ 打印「最后完成的测试文件」+ 负载提示 +
#      日志路径，并以 exit 124 明确失败（**不是**神秘超时）。
#   ③ **并发 pnpm 预检**：并发 pnpm install/build 会改写 node_modules ⇒ 与本轮争用
#      并让结果失真 ⇒ 启动前直接拒绝并说清原因。
#
# ⚠️ **刻意不做「负载闸」**：load average 在 macOS 上被 I/O 等待放大，**分不清**
#   「桌面常驻负载」与「构建风暴」。实弹标定：常驻 load1≈11 时套件 **113s 全绿**，
#   load1≈4 时 **78s 全绿** ⇒ 按 load 设闸会**误伤正常运行**（误报闸比没闸更坏：
#   人只会学会绕过它）。⇒ 改用「只在真慢时才触发」的看门狗（无误报）。
#
# 约束：bash 3.2 兼容（macOS 自带 /bin/bash = 3.2，禁 bash4 专有语法）；
# 变量一律 ${var} 形式（过 shell-var-boundary-check：$var 后紧跟多字节字符会被吸进变量名）。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WEB_DIR="${ROOT}/web"
VITEST="${WEB_DIR}/node_modules/.bin/vitest"
LOG="${BQ_WEB_TEST_LOG:-/tmp/bianque-web-test-$(date +%Y%m%d-%H%M%S).log}"
BUDGET="${BQ_WEB_TEST_BUDGET:-600}"

# ⚠️ **必须 cd 进 web/**：vitest 的 root 由「cwd 找到的配置文件」决定 ⇒ cwd 在仓库根时
#   它找不到 web/vite.config.ts ⇒ root=仓库根、testTimeout 回落缺省 5s、include 变全仓
#   ⇒ 判定面静默放大（实弹：扫到 .gomodcache-mavis/** 里第三方自带的 *.spec.js/
#   *.test.js，依赖 QUnit/tape/swagger-client ⇒ 必然失败；web/src/utils/chunking.test.ts
#   也因 node_modules 解析到仓库根而失败）。★ 改这个脚本时**先确认这行还在**。
cd "${WEB_DIR}" || exit 1

fail() {
    echo "" >&2
    echo "web-test 拒绝执行：${1}" >&2
    echo "（日志文件：${LOG}）" >&2
    exit 1
}

# ── 预检 1：node_modules 在位 ──
[ -d "${WEB_DIR}/node_modules" ] || fail "web/node_modules 未安装：cd web && pnpm install"

# ── 预检 2：vitest 可执行文件在位（**直接调本地 bin**，不经 pnpm——
#    pnpm 不转发 CLI 参数给 vitest，仓库纪律：判据要落在配置/代码上，不是命令行）──
[ -x "${VITEST}" ] || fail "找不到 ${VITEST}（web/node_modules 未装或 vitest 缺失）"

# ── 预检 3：并发 pnpm 改写依赖/产物（会与本轮争用 node_modules 并让结果失真）──
CONCURRENT="$(pgrep -f 'pnpm (install|add|remove|update|build)' 2>/dev/null | tr '\n' ' ')"
if [ -n "${CONCURRENT}" ]; then
    fail "检测到并发 pnpm 改写依赖/产物（pid: ${CONCURRENT}）——会与本轮争用 node_modules 并让结果失真；等它跑完再试"
fi

echo "web-test：日志 ${LOG}（预算 ${BUDGET}s）"
START="$(date +%s)"

# ── 执行：verbose reporter ⇒ 日志里逐条带文件路径（卡点可定位）──
"${VITEST}" run --reporter=verbose > "${LOG}" 2>&1 &
VITEST_PID=$!

# ── 看门狗：只在真慢时触发（无误报），并给出可行动诊断 ──
while kill -0 "${VITEST_PID}" 2>/dev/null; do
    NOW="$(date +%s)"
    ELAPSED=$((NOW - START))
    if [ "${ELAPSED}" -gt "${BUDGET}" ]; then
        LAST="$(grep -oE 'src/[^ ]+\.test\.(ts|tsx)' "${LOG}" 2>/dev/null | tail -1)"
        echo "" >&2
        echo "web-test 超时：已跑 ${ELAPSED}s（预算 ${BUDGET}s）仍未结束 ⇒ 判定「被并发拖慢」而非「套件本身慢」。" >&2
        echo "  最后完成的测试文件：${LAST:-（日志里还没有完成记录 ⇒ 卡在第一个文件）}" >&2
        echo "  诊断动作：uptime 看负载；确认没有与 Go 侧重型命令并发；必要时调大 BQ_WEB_TEST_BUDGET。" >&2
        echo "  日志：${LOG}" >&2
        pkill -P "${VITEST_PID}" 2>/dev/null
        kill "${VITEST_PID}" 2>/dev/null
        wait "${VITEST_PID}" 2>/dev/null
        exit 124
    fi
    sleep 5
done

wait "${VITEST_PID}"
RC=$?
END="$(date +%s)"

# ── 判定面自检：vitest 的 root 必须是 web/（否则测试范围被静默放大）──
#    实弹教训：漏 cd 进 web/ ⇒ root=仓库根 ⇒ 扫到 .gomodcache-mavis/** 里第三方自带的
#    *.spec.js/*.test.js（依赖 QUnit/tape ⇒ 必失败）⇒ 16 个假失败 + chunking.test.ts
#    因 node_modules 解析到仓库根而失败。⇒ 这里把「判定面」显式断言出来。
VITEST_ROOT="$(grep -m1 -oE 'RUN  v[0-9.]+ .*' "${LOG}" 2>/dev/null | awk '{print $3}')"
if [ -n "${VITEST_ROOT}" ] && [ "${VITEST_ROOT}" != "${WEB_DIR}" ]; then
    echo "" >&2
    echo "web-test：判定面异常：vitest root=${VITEST_ROOT} ≠ ${WEB_DIR} ⇒ 本轮测试范围不是 web/（会被扫到仓库里的第三方测试），结果不可信。" >&2
    echo "  日志：${LOG}" >&2
    RC=2
fi

# ── 汇总上屏（日志里是全量 verbose，stdout 只给摘要 + 失败详情）──
grep -E '^ *(Test Files|Tests|Duration|Start at)' "${LOG}" 2>/dev/null || true
if [ "${RC}" -ne 0 ]; then
    echo "" >&2
    echo "--- 失败详情（日志尾部 80 行）---" >&2
    tail -80 "${LOG}" >&2
fi
echo "web-test：exit=${RC} 耗时=$((END - START))s 日志=${LOG}"
exit "${RC}"
