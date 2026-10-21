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

# ── 装配面（镜像模式的产物上下文）──
# 批次三百八十六实弹：`--image` 模式**从未跑通过**（工具产物路径写成 bin/release/…，
# 实际在 tools/dist/）⇒ 一跑就 cp 报错。修法 = 产物路径**单源** + 装配面抽成纯函数。
# 判据：① 装配函数**行为**（四件齐 ⇒ 铺进上下文；缺件 ⇒ 非零并点名）；② 两模式
# 共用同一份路径变量（结构上不可能再分叉）——这是**结构检查**，但它检查的是
# 「两个代码路径是否引用同一单源」，不是「某段文本是否等于自己」。
echo "── 装配面（--image 产物上下文）──"
CTXLIB="$ROOT/scripts/lib/deploy-context.sh"
if [ ! -f "$CTXLIB" ]; then
  FAIL=$((FAIL + 1)); echo "  ❌ 找不到装配面 $CTXLIB" >&2
else
  # shellcheck source=scripts/lib/deploy-context.sh
  source "$CTXLIB"
  TMPD="$(mktemp -d)"
  mkdir -p "$TMPD/in"
  printf 'main\n'   > "$TMPD/in/main.bin"
  printf 'tools\n'  > "$TMPD/in/tools.bin"
  printf 'cert\n'   > "$TMPD/in/ca.crt"
  printf 'zone\n'   > "$TMPD/in/zoneinfo.zip"
  if deploy_context_assemble "$TMPD/ctx" "$TMPD/in/main.bin" "$TMPD/in/tools.bin" \
       "$TMPD/in/ca.crt" "$TMPD/in/zoneinfo.zip" >/dev/null 2>&1 && \
     [ -f "$TMPD/ctx/bianque-linux-amd64" ] && [ -f "$TMPD/ctx/bianque-tools-linux-amd64" ] && \
     [ -f "$TMPD/ctx/ca-certificates.crt" ] && [ -f "$TMPD/ctx/zoneinfo.zip" ]; then
    PASS=$((PASS + 1)); echo "  ✅ 装配面：四件产物齐备时铺进上下文（四个文件名正确）"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 装配面：四件齐备时未正确铺进上下文" >&2
  fi
  out="$(deploy_context_assemble "$TMPD/ctx2" "$TMPD/in/main.bin" "$TMPD/in/tools.bin" \
         "$TMPD/in/ca.crt" "$TMPD/in/NOPE.zip" 2>&1)"; rc=$?
  if [ "$rc" -ne 0 ] && printf '%s' "$out" | grep -q "NOPE.zip"; then
    PASS=$((PASS + 1)); echo "  ✅ 装配面：缺件时非零退出且点名缺失文件"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 装配面：缺件时未非零退出/未点名（rc=${rc}）" >&2
  fi
  # 基镜像渲染：只换 FROM，且**不动源文件**
  printf 'FROM docker.m.daocloud.io/library/alpine:3.20\nRUN true\n' > "$TMPD/Dockerfile.src"
  deploy_context_render_dockerfile "$TMPD/Dockerfile.src" "$TMPD/Dockerfile.out" "alpine:3.20"
  if grep -q "^FROM alpine:3.20" "$TMPD/Dockerfile.out" && \
     grep -q "docker.m.daocloud.io" "$TMPD/Dockerfile.src"; then
    PASS=$((PASS + 1)); echo "  ✅ 基镜像渲染：输出换 FROM、源文件零改动"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 基镜像渲染：输出未换 FROM 或源文件被改" >&2
  fi
  rm -rf "$TMPD"
fi

echo "── 产物路径单源（两模式不得各写一份）──"
if grep -q 'bin/release/bianque-tools' "$DEPLOY"; then
  FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 仍写字面量 bin/release/bianque-tools…（工具产物实际在 tools/dist/）" >&2
else
  PASS=$((PASS + 1)); echo "  ✅ 脚本中无 bin/release/bianque-tools 字面量"
fi
n_tools_ref="$(grep -c '"\$TOOLS_BIN"' "$DEPLOY" || true)"
if [ "${n_tools_ref:-0}" -ge 2 ]; then
  PASS=$((PASS + 1)); echo "  ✅ 工具产物路径经 \$TOOLS_BIN 单源引用（${n_tools_ref} 处：两模式共用）"
else
  FAIL=$((FAIL + 1)); echo "  ❌ 工具产物路径未两模式共用 \${TOOLS_BIN}（命中 ${n_tools_ref:-0} 处）" >&2
fi
if grep -q "scripts/lib/deploy-context.sh" "$DEPLOY"; then
  PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 引用了装配面文件"
else
  FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 未引用装配面文件" >&2
fi

echo
if [ "$FAIL" -eq 0 ]; then
  echo "check-deploy-gate: 通过（$PASS 项）"
  exit 0
fi
echo "check-deploy-gate: 失败（通过 ${PASS}，失败 ${FAIL}）" >&2
exit 1
