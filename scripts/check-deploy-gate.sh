#!/usr/bin/env bash
# check-deploy-gate.sh — 部署后健康闸的**判定面**门禁（批次三百八十五）。
#
# 判据是**行为**，不是文本：直接 source 判定面、喂边界值、断言退出码。
# 形态纪律：判定点抽在 scripts/lib/deploy-gate.sh（纯函数），本脚本是它的
# 决策矩阵测试；deploy-215.sh 调同一入口（生产代码与测试走同一函数，
# 不复制判定逻辑——复制的判定会随脚本漂移）。
#
# 覆盖面（每条都对应一个真实踩过的形态）：
#   ① 全绿 → 放行
#   ② 容器 unhealthy → 拦（探针连续失败）
#   ③ 容器 starting → 拦（起都没起来不算通过）
#   ④ /health 503 → 拦（实弹形态：启动期 /health 已 503，脚本却报「部署完成」）
#   ⑤ /health 503 但 body 里含 "status":"ok" → **仍拦**（判据不得被 body 文本带偏：
#      子检查项各自也带 status 字段，文本匹配会命中局部 ok 而放过整体 error）
#   ⑥ /console 404 → 拦（控制台内嵌资源没生效）
#   ⑦ 版本与期望不符 → 拦（发出去的不是本次要发的东西）
#   ⑧ 版本为空 → 拦（取样失败不能当通过）
#   ⑨ 接线检查：deploy-215.sh 必须真的调判定面并据此非零退出（门禁未被接线 = 恒绿）
#
# 退出码：0=通过；1=有判据被违反。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LIB="$ROOT/scripts/lib/deploy-gate.sh"
DEPLOY="$ROOT/scripts/deploy-215.sh"

[ -f "$LIB" ] || { echo "check-deploy-gate: 找不到判定面 $LIB" >&2; exit 1; }
# shellcheck source=scripts/lib/deploy-gate.sh
source "$LIB"

PASS=0
FAIL=0

# expect <期望退出码> <用例名> <容器状态> <health码> <health body> <console码> <实版本> <期望版本>
expect() {
  local want="$1" name="$2"
  shift 2
  local out rc
  out="$(deploy_gate_verdict "$@" 2>&1)"
  rc=$?
  if [ "$rc" = "$want" ]; then
    PASS=$((PASS + 1))
    printf '  ✅ %-52s 期望 %s 实得 %s\n' "$name" "$want" "$rc"
  else
    FAIL=$((FAIL + 1))
    printf '  ❌ %-52s 期望 %s 实得 %s\n' "$name" "$want" "$rc"
    printf '%s\n' "$out" | sed 's/^/       /'
  fi
}

BODY_OK='{"code":0,"data":{"checks":[{"name":"db","status":"ok"}],"status":"ok"},"message":"success"}'
BODY_503='{"code":503,"data":{"checks":[{"name":"db","status":"ok"},{"name":"mcp-url","status":"error"}],"status":"error"},"message":"service unhealthy"}'
BODY_503_BUT_OK_TEXT='{"code":503,"data":{"checks":[{"name":"db","status":"ok"}],"status":"ok"},"message":"service unhealthy"}'

echo "── 判定面决策矩阵 ──"
expect 0 "① 全绿"                       "Up 1 minute (healthy)" 200 "$BODY_OK" 200 "adf4783c" "adf4783c"
expect 1 "② 容器 unhealthy"             "Up 1 minute (unhealthy)" 200 "$BODY_OK" 200 "adf4783c" "adf4783c"
expect 1 "③ 容器 starting"              "Up 30 seconds (health: starting)" 503 "$BODY_503" 200 "adf4783c" "adf4783c"
expect 1 "④ /health 503"                "Up 1 minute (healthy)" 503 "$BODY_503" 200 "adf4783c" "adf4783c"
expect 1 "⑤ 503 但 body 含 status:ok"   "Up 1 minute (healthy)" 503 "$BODY_503_BUT_OK_TEXT" 200 "adf4783c" "adf4783c"
expect 1 "⑥ /console 404"               "Up 1 minute (healthy)" 200 "$BODY_OK" 404 "adf4783c" "adf4783c"
expect 1 "⑦ 版本不符"                   "Up 1 minute (healthy)" 200 "$BODY_OK" 200 "fad8715" "adf4783c"
expect 1 "⑧ 版本为空"                   "Up 1 minute (healthy)" 200 "$BODY_OK" 200 "" "adf4783c"

echo "── 接线检查（判定面必须被 deploy-215.sh 真正使用）──"
if [ ! -f "$DEPLOY" ]; then
  echo "  ❌ 找不到 $DEPLOY" >&2
  FAIL=$((FAIL + 1))
else
  if grep -q "deploy_gate_verdict" "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 调用了判定面 deploy_gate_verdict"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 未调用判定面 deploy_gate_verdict" >&2
  fi
  # 调用之后必须存在「判定失败即非零退出」的路径（否则又是假绿）。
  if grep -qE "deploy_gate_verdict" "$DEPLOY" && \
     awk '/deploy_gate_verdict/{f=1} f&&/exit 1/{found=1} END{exit !found}' "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 在判定失败时有 exit 1 路径"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 判定失败后无非零退出路径（假绿）" >&2
  fi
  if grep -q "scripts/lib/deploy-gate.sh" "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 引用了判定面文件"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 未引用判定面文件" >&2
  fi
fi

echo
if [ "$FAIL" -eq 0 ]; then
  echo "check-deploy-gate: 通过（$PASS 项）"
  exit 0
fi
echo "check-deploy-gate: 失败（通过 ${PASS}，失败 ${FAIL}）" >&2
exit 1
