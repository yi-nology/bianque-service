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
#   ⑩ 装配面：四件齐备时铺进上下文；缺件 ⇒ 非零并点名
#   ⑪ 基镜像渲染：换 FROM 与基镜像指纹、源文件零改动、**与版本无关**（写死某个钉版号
#      ⇒ 与仓内文件永不匹配 ⇒ 静默空操作）、无 alpine FROM ⇒ 非零
#   ⑫ 产物路径单源：两模式不得各写一份字面量
#   ⑬ 运行时定义单源：基镜像钉版（非 latest/edge）、deploy/compose 下**只有一份**
#      Dockerfile、版本**从 Dockerfile 派生**（脚本/装配面不写死版本字面量）、
#      仓库 compose 的探针是 /readyz（不是 /health 深检）
#   ⑭ 发版行为（**行为级**）：用 stub 真跑一遍 rsync 路径，看它**实际**同步了什么——
#      运行时定义（Dockerfile + compose）必须真的进生产构建面。
#      「仓库里有」不等于「发版送到了服务器」：这正是批次三百八十七的缺陷本体。
#   ⑮⑯⑰ 版本核对（2026-10-31 实弹）：工作区编译 ⇒ 版本串带 `-dirty` ⇒ 严格相等
#      让**每次部署假红** ⇒ 只放宽 `<sha>-dirty`；**前缀包含仍拦**；放行时显式告警。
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
# ⑮⑯⑰（2026-10-31 实弹）：发版在**工作区**编译 ⇒ 版本串天生带 `-dirty`
# （实测 `edee49d5-dirty`）⇒ 严格相等让**每次部署都假红**（部署其实成功）。
# 修法 = 只放宽 `<sha>-dirty` 这一种形态；**不放宽成前缀包含**。
expect 0 "⑮ 版本带 -dirty（工作区态）→ 放行" "Up 1 minute (healthy)" 200 "$BODY_OK" 200 "adf4783c-dirty" "adf4783c"
expect 1 "⑯ 版本仅开头包含 want（-dirty-old）→ 拦" "Up 1 minute (healthy)" 200 "$BODY_OK" 200 "adf4783c-dirty-old" "adf4783c"
expect 1 "⑯b 期望版本为空 → 拦"           "Up 1 minute (healthy)" 200 "$BODY_OK" 200 "adf4783c" ""
# ⑰ 放行时必须**显式告警** dirty（可见的宽松好过静默的宽松）
# ⚠️ 断言口径：必须**先过放行（rc=0）再查告警文案**，且查的是**告警专用文案**。
#    只 grep "dirty" 会命中**失败分支**里的「容器内 'xxx-dirty' != 期望」⇒
#    判据无牙（退回修复后照样绿）——本条就是这么抓出自己的。
dirty_out="$(deploy_gate_verdict "Up 1 minute (healthy)" 200 "$BODY_OK" 200 "adf4783c-dirty" "adf4783c" 2>&1)"; dirty_rc=$?
if [ "$dirty_rc" -eq 0 ] && printf '%s' "$dirty_out" | grep -q "产物带 -dirty"; then
  PASS=$((PASS + 1)); echo "  ✅ 放行 dirty 产物时显式告警（含 dirty 标记）"
else
  FAIL=$((FAIL + 1)); echo "  ❌ 放行 dirty 产物时未告警（rc=${dirty_rc}；静默放宽 ⇒ 人误以为发出去的是仓库那份）" >&2
fi

echo "── 传输判定面（内容判等 + 传输后逐字节校验）──"
TXLIB="$ROOT/scripts/lib/deploy-transfer.sh"
if [ ! -f "$TXLIB" ]; then
  FAIL=$((FAIL + 1)); echo "  ❌ 找不到传输判定面 $TXLIB" >&2
else
  # shellcheck source=scripts/lib/deploy-transfer.sh
  source "$TXLIB"
  # expect2 <期望退出码> <用例名> <函数名> <入参...>
  expect2() {
    local want="$1" name="$2" fn="$3"
    shift 3
    local rc
    "${fn}" "$@" >/dev/null 2>&1
    rc=$?
    if [ "$rc" -eq "$want" ]; then
      PASS=$((PASS + 1)); echo "  ✅ ${name}（期望 ${want} 实得 ${rc}）"
    else
      FAIL=$((FAIL + 1)); echo "  ❌ ${name}（期望 ${want} 实得 ${rc}）" >&2
    fi
  }
  expect2 0 "同版（两端哈希一致）⇒ 免传"           deploy_transfer_same_verdict aaa111 aaa111
  expect2 1 "远端哈希为空 ⇒ 需传输（不得判同版）"   deploy_transfer_same_verdict aaa111 ""
  expect2 1 "本地哈希为空 ⇒ 需传输"                deploy_transfer_same_verdict "" aaa111
  expect2 1 "两端皆空 ⇒ 需传输（空==空非内容相等）" deploy_transfer_same_verdict "" ""
  expect2 1 "两端哈希不同 ⇒ 需传输"                deploy_transfer_same_verdict aaa111 bbb222
  expect2 0 "传输后两端一致 ⇒ 校验通过"            deploy_transfer_verify_verdict aaa111 aaa111
  expect2 1 "传输后两端不同 ⇒ 校验不符（须中止）"   deploy_transfer_verify_verdict aaa111 bbb222
  expect2 1 "远端哈希为空 ⇒ 校验不符"              deploy_transfer_verify_verdict aaa111 ""
  expect2 1 "两端皆空 ⇒ 校验不符（不得判通过）"     deploy_transfer_verify_verdict "" ""
  # 接线：发版脚本必须**走同一判定面**（复制判定会随脚本漂移）
  if grep -q "scripts/lib/deploy-transfer.sh" "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 引用了传输判定面文件"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 未引用传输判定面文件" >&2
  fi
  if grep -q "deploy_transfer_same_verdict" "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 调用了同版判等判定面"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 未调用同版判等判定面" >&2
  fi
  if grep -q "deploy_transfer_verify_verdict" "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 调用了传输后校验判定面"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 未调用传输后校验判定面" >&2
  fi
fi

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
  # 基镜像渲染：只换 FROM 与基镜像指纹，且**不动源文件**
  printf 'FROM docker.m.daocloud.io/library/alpine:3.24.2\nLABEL bq.runtime.base="docker.m.daocloud.io/library/alpine:3.24.2"\nRUN true\n' > "$TMPD/Dockerfile.src"
  if deploy_context_render_dockerfile "$TMPD/Dockerfile.src" "$TMPD/Dockerfile.out" "alpine:3.24.2" && \
     grep -q "^FROM alpine:3.24.2" "$TMPD/Dockerfile.out" && \
     grep -q 'bq.runtime.base="alpine:3.24.2"' "$TMPD/Dockerfile.out" && \
     grep -q "docker.m.daocloud.io" "$TMPD/Dockerfile.src"; then
    PASS=$((PASS + 1)); echo "  ✅ 基镜像渲染：输出换 FROM 与基镜像指纹、源文件零改动"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 基镜像渲染：输出未换 FROM/指纹或源文件被改" >&2
  fi
  # 渲染必须**与版本无关**：此前匹配写死 `alpine:3.20` ⇒ 与仓内文件永不匹配 ⇒
  # 静默空操作（旧实现的兜底永远是空操作，失败时只会再失败一次）。
  printf 'FROM alpine:3.24.2\nRUN true\n' > "$TMPD/Dockerfile.src2"
  if deploy_context_render_dockerfile "$TMPD/Dockerfile.src2" "$TMPD/Dockerfile.out2" "alpine:3.24.2" && \
     grep -q "^FROM alpine:3.24.2" "$TMPD/Dockerfile.out2"; then
    PASS=$((PASS + 1)); echo "  ✅ 基镜像渲染：与版本无关（任意钉版都能渲染）"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 基镜像渲染：换版本后渲染失效（匹配写死了某个版本）" >&2
  fi
  # 没有 alpine FROM ⇒ 非零退出（不静默复制原样出去让构建器报错）
  printf 'FROM scratch\nRUN true\n' > "$TMPD/Dockerfile.src3"
  if deploy_context_render_dockerfile "$TMPD/Dockerfile.src3" "$TMPD/Dockerfile.out3" "alpine:3.24.2" 2>/dev/null; then
    FAIL=$((FAIL + 1)); echo "  ❌ 基镜像渲染：源文件无 alpine FROM 时未非零退出（静默放行）" >&2
  else
    PASS=$((PASS + 1)); echo "  ✅ 基镜像渲染：源文件无 alpine FROM 时非零退出"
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
# ⭐ 产物路径**可覆盖**只是门禁测试缝（CI/fresh clone 上没有预构建产物）；
#   缺省值必须仍是仓内真实路径 ⇒ 覆盖不得悄悄改变真实发版路径。
if grep -q 'BQ_DEPLOY_REL_BIN:-bin/release/bianque-linux-amd64' "$DEPLOY" && \
   grep -q 'BQ_DEPLOY_TOOLS_BIN:-tools/dist/bianque-tools-linux-amd64' "$DEPLOY"; then
  PASS=$((PASS + 1)); echo "  ✅ 产物路径缺省仍是仓内真实路径（覆盖只作门禁测试缝）"
else
  FAIL=$((FAIL + 1)); echo "  ❌ 产物路径缺省值漂移（测试缝不得改变真实发版路径）" >&2
fi

echo "── 运行时定义单源（基镜像钉版 + 唯一 Dockerfile + 版本不写死）──"
DF="$ROOT/deploy/compose/Dockerfile"
if [ ! -f "$DF" ]; then
  FAIL=$((FAIL + 1)); echo "  ❌ 找不到运行时 Dockerfile $DF" >&2
else
  # ① 钉版：浮动 tag ⇒ 同一份代码在不同时间部署得到不同 userland（不可复现）
  if grep -qE '^FROM[[:space:]]+[^[:space:]]*alpine:(latest|edge)([[:space:]]|$)' "$DF"; then
    FAIL=$((FAIL + 1)); echo "  ❌ 运行时 Dockerfile 用浮动基镜像 tag（latest/edge）⇒ 部署不可复现" >&2
  else
    PASS=$((PASS + 1)); echo "  ✅ 运行时 Dockerfile 基镜像钉版（非 latest/edge）"
  fi
  # ② 唯一：deploy/compose 下不得再有第二份运行时定义（两份会漂移 ⇒ 换发版方式 = 换运行时）
  if [ -f "$ROOT/deploy/compose/Dockerfile.runtime" ]; then
    FAIL=$((FAIL + 1)); echo "  ❌ deploy/compose/Dockerfile.runtime 仍在 ⇒ 两份运行时定义会漂移" >&2
  else
    PASS=$((PASS + 1)); echo "  ✅ deploy/compose 下只有一份运行时 Dockerfile"
  fi
  # ③ 版本派生（纯函数）：基镜像版本只从运行时定义取
  if bv="$(deploy_context_base_version "$DF" 2>/dev/null)" && [ -n "$bv" ]; then
    PASS=$((PASS + 1)); echo "  ✅ 基镜像版本可从运行时定义派生（${bv}）"
    # ④ 候选表与运行时定义同版本、且非浮动
    badcand=0
    while IFS= read -r c; do
      case "$c" in
        *":${bv}") ;;
        *) badcand=1 ;;
      esac
      case "$c" in
        *:latest|*:edge) badcand=1 ;;
      esac
    done < <(deploy_context_base_candidates "$bv")
    if [ "$badcand" -eq 0 ]; then
      PASS=$((PASS + 1)); echo "  ✅ 基镜像候选表与运行时定义同版本且非浮动"
    else
      FAIL=$((FAIL + 1)); echo "  ❌ 基镜像候选表与运行时定义不同版本/含浮动 tag" >&2
    fi
    # ⑤ 版本字面量不得散落到脚本与装配面（版本单源在 Dockerfile）
    if grep -qE 'alpine:[0-9]+\.[0-9]+' "$DEPLOY" "$CTXLIB"; then
      FAIL=$((FAIL + 1)); echo "  ❌ 发版脚本/装配面里写死了基镜像版本字面量（应从 Dockerfile 派生）" >&2
    else
      PASS=$((PASS + 1)); echo "  ✅ 发版脚本/装配面无基镜像版本字面量（版本单源在运行时定义）"
    fi
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 基镜像版本无法从运行时定义派生" >&2
  fi
  # ⑥ 仓库 compose 的探针必须是 /readyz（深检 /health 会把依赖故障放大成平台故障）
  #    只看 healthcheck 的 test 行——注释里出现的 /health 片段（诊断面说明）不是探针。
  BIQ_BLOCK="$(awk '/^  bianque:/{f=1} f&&/^  [a-z0-9_-]+:/&&!/^  bianque:/{exit} f' \
                "$ROOT/deploy/compose/docker-compose.yml")"
  BIQ_TEST="$(printf '%s' "$BIQ_BLOCK" | grep -E '^[[:space:]]*test:' | head -n1)"
  if printf '%s' "$BIQ_TEST" | grep -q "readyz" && \
     ! printf '%s' "$BIQ_TEST" | grep -qE '8900/health'; then
    PASS=$((PASS + 1)); echo "  ✅ 仓库 compose 的 bianque 探针为 /readyz（不是 /health 深检）"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 仓库 compose 的 bianque 探针不是 /readyz（实测：${BIQ_TEST:-未找到 test 行}）" >&2
  fi
fi

echo "── 发版行为（rsync 路径实际同步了什么）──"
# 行为级判据：用 stub 真跑一遍 deploy-215.sh 的 rsync 路径，看它**实际**同步了哪些文件。
# 「仓库里有 Dockerfile」不等于「发版把它送到了服务器」——这正是本批的缺陷本体
# （生产上构建用的 Dockerfile/compose 是手工副本 ⇒ 仓库侧运行时改动对生产是空操作）。
# 判据不 grep 脚本源码（自指=恒绿），而是读 stub 记录的**实际调用**。
STUB="$(mktemp -d)"
mkdir -p "$STUB/bin" "$STUB/in"
export STUB_LOG="$STUB/calls.log"
: > "$STUB_LOG"
# ⭐ **占位产物**（2026-11-12 实弹）：门禁要真跑 rsync 路径，但 CI/fresh clone 上
#   **没有** bin/release / tools/dist 产物（release-standalone 不在 CI 门禁面里）
#   ⇒ 门禁若依赖真实产物：本地绿、CI 红 ⇒ 两地结论不一致 ⇒ 门禁的结论不可复现。
#   ⇒ 用占位产物跑通整条路径（basename 与真实产物一致 ⇒「同步了什么」的判据依然成立），
#   且**不往仓内写任何文件**。
echo "stub main binary"  > "$STUB/in/bianque-linux-amd64"
echo "stub tools binary" > "$STUB/in/bianque-tools-linux-amd64"
chmod +x "$STUB/in/bianque-linux-amd64" "$STUB/in/bianque-tools-linux-amd64"
cat > "$STUB/bin/make" <<'STUBEOF'
#!/usr/bin/env bash
echo "make $*" >> "$STUB_LOG"
exit 0
STUBEOF
cat > "$STUB/bin/rsync" <<'STUBEOF'
#!/usr/bin/env bash
echo "rsync $*" >> "$STUB_LOG"
# ⭐ 忠实建模（2026-11-12 实弹）：此前本 stub 是「空操作成功」——于是部署脚本新增的
#   「传输后逐字节校验」在 stub 下**必然**失败（远端没有该文件、ssh 也不回答哈希）
#   ⇒ 脚本在第一个二进制后中止 ⇒ 后面「同步了 Dockerfile/compose/第二个二进制」
#   三条判据被**连带**判红（假红：门禁测的是假路径）。
#   ⇒ 现在真的把源文件落到「远端」路径（假远端 = 本地目录）。
#   STUB_CORRUPT=1 ⇒ 落**错误内容**（模拟「尺寸对、内容错」的坏传输）⇒ 门禁必须红。
src=""
dst=""
n=0
for a in "$@"; do
  case "$a" in
    -*) continue ;;
  esac
  n=$((n + 1))
  if [ "$n" -eq 1 ]; then src="${a}"; elif [ "$n" -eq 2 ]; then dst="${a}"; fi
done
[ -n "${src}" ] && [ -n "${dst}" ] || exit 0
if [ ! -f "${src}" ]; then
  echo "rsync: source ${src} not found" >&2
  exit 23
fi
# 目标形态 remote:path（路径内无冒号 ⇒ 取最后一个冒号之后的部分）
path="${dst##*:}"
mkdir -p "$(dirname "${path}")"
if [ -n "${STUB_CORRUPT:-}" ]; then
  echo "corrupted payload" > "${path}"
elif ! ln "${src}" "${path}" 2>/dev/null; then
  cp "${src}" "${path}" 2>/dev/null || exit 23
fi
exit 0
STUBEOF
cat > "$STUB/bin/nc" <<'STUBEOF'
#!/usr/bin/env bash
echo "nc $*" >> "$STUB_LOG"
# NOTE: the connectivity preflight (batch 549) probes the target TCP port via nc.
# This stub models a REACHABLE target, so nc must succeed -- otherwise the preflight
# blocks the rsync path and this gate can no longer observe what it is meant to observe.
exit 0
STUBEOF
cat > "$STUB/bin/docker" <<'STUBEOF'
#!/usr/bin/env bash
echo "docker $*" >> "$STUB_LOG"
exit 0
STUBEOF
cat > "$STUB/bin/ssh" <<'STUBEOF'
#!/usr/bin/env bash
echo "ssh $*" >> "$STUB_LOG"
cmd="$*"
case "$cmd" in
  *"sha256sum "*)
    # 忠实建模（2026-11-12 实弹）：远端 sha256sum 从**假远端目录**取真实文件哈希；
    # 文件不存在 ⇒ 输出为空（与真机 sha256sum 2>/dev/null 的行为一致）。
    p="$(echo "${cmd}" | awk '{for (i=1;i<=NF;i++) if ($i=="sha256sum") {print $(i+1); exit}}')"
    sha256sum "${p}" 2>/dev/null | cut -d' ' -f1
    exit 0
    ;;
  *"SELECT count"*)  echo 0 ;;
  *"Health.Status"*) echo healthy ;;
  *"/health"*)       printf '%s\n' '{"code":0,"data":{"checks":[{"name":"db","status":"ok"}],"status":"ok"},"message":"success"}'; echo 200 ;;
  *"/console"*)      echo 200 ;;
  *"{{.Status}}"*)   echo "Up 1 minute (healthy)" ;;
  *"-version"*)      echo "$STUB_EXPECT_VER" ;;
esac
exit 0
STUBEOF
chmod +x "$STUB/bin"/* 2>/dev/null
# 与发版脚本缺省 VER 同形（Makefile VERSION=git describe）：stub 回报的「容器内版本」
# 必须是脚本真正会期望的形态，否则 ⑭ 行为测试因戳形错位假红（2026-11-26 实弹）。
export STUB_EXPECT_VER="$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)"
# 目标指向不可达地址：万一 stub 失效，真实 ssh/rsync 也够不到生产（安全兜底）
deploy_out="$(PATH="$STUB/bin:$PATH" \
  BQ_DEPLOY_REMOTE="deploy-gate-test@127.0.0.1:1" \
  BQ_DEPLOY_DIR="$STUB/remote" \
  BQ_DEPLOY_DRAIN_TIMEOUT=0 \
  BQ_DEPLOY_REL_BIN="$STUB/in/bianque-linux-amd64" \
  BQ_DEPLOY_TOOLS_BIN="$STUB/in/bianque-tools-linux-amd64" \
  bash "$DEPLOY" 2>&1)"; deploy_rc=$?
if [ "$deploy_rc" -eq 0 ]; then
  PASS=$((PASS + 1)); echo "  ✅ rsync 路径在 stub 下跑通（健康闸放行）"
else
  FAIL=$((FAIL + 1)); echo "  ❌ rsync 路径在 stub 下未跑通（rc=${deploy_rc}）" >&2
  printf '%s\n' "$deploy_out" | tail -15 | sed 's/^/       /'
fi
if grep -qE '^rsync .*Dockerfile ' "$STUB_LOG" && \
   grep -qE '^rsync .*docker-compose\.yml ' "$STUB_LOG"; then
  PASS=$((PASS + 1)); echo "  ✅ rsync 路径实际同步了 Dockerfile 与 compose（仓库定义进了生产构建面）"
else
  FAIL=$((FAIL + 1)); echo "  ❌ rsync 路径未同步 Dockerfile/compose（仓库侧运行时定义对生产是空操作）" >&2
fi
# 二进制同步判据：**线上压缩**的 rsync（`rsync -z`）——慢路径（DERP 中继 ≈50 KB/s）
# 裸传 109 MB 实测 37 分钟，发版窗口会被传输吃掉 ⇒ 压缩是这条路径的必要条件，
# 钉住它（去掉 -z 即红：慢路径回退无人察觉）。
if grep -qE '^rsync -z .*bianque-linux-amd64 ' "$STUB_LOG" && \
   grep -qE '^rsync -z .*bianque-tools-linux-amd64 ' "$STUB_LOG"; then
  PASS=$((PASS + 1)); echo "  ✅ rsync 路径仍同步两个二进制（线上压缩，既有行为未回归）"
else
  FAIL=$((FAIL + 1)); echo "  ❌ rsync 路径未同步二进制（或未开线上压缩 -z）" >&2
fi
# 跑通 ⇒ 必须**真的**走到 compose build（否则「跑通」只是提前退出前的假象）
if grep -q 'docker compose build' "$STUB_LOG"; then
  PASS=$((PASS + 1)); echo "  ✅ 传输与校验后确实进入了 compose build（跑通 = 走完整条路）"
else
  FAIL=$((FAIL + 1)); echo "  ❌ 未进入 compose build（rsync 路径并未走完 ⇒ 上一条判据无牙）" >&2
fi

# ⭐ 变异验证（2026-11-12 实弹）：把「传输」改成落**错误内容**（尺寸对、内容错的
#   坏传输）⇒ 部署脚本必须**非零退出**、且**不得**进入 compose build。
#   这条证明「传输后校验」不是摆设：不验 ⇒ 坏产物零阻力进生产（缺陷本体）。
: > "$STUB_LOG"
corrupt_out="$(PATH="$STUB/bin:$PATH" \
  STUB_CORRUPT=1 \
  BQ_DEPLOY_REMOTE="deploy-gate-test@127.0.0.1:1" \
  BQ_DEPLOY_DIR="$STUB/remote2" \
  BQ_DEPLOY_DRAIN_TIMEOUT=0 \
  BQ_DEPLOY_REL_BIN="$STUB/in/bianque-linux-amd64" \
  BQ_DEPLOY_TOOLS_BIN="$STUB/in/bianque-tools-linux-amd64" \
  bash "$DEPLOY" 2>&1)"; corrupt_rc=$?
if [ "$corrupt_rc" -ne 0 ]; then
  PASS=$((PASS + 1)); echo "  ✅ 坏传输被拦下（部署脚本非零退出，rc=${corrupt_rc}）"
else
  FAIL=$((FAIL + 1)); echo "  ❌ 坏传输未被拦下（部署脚本仍返回 0 ⇒ 坏产物会直接上线）" >&2
fi
if printf '%s' "$corrupt_out" | grep -q '传输后校验不符'; then
  PASS=$((PASS + 1)); echo "  ✅ 坏传输时明确点名「传输后校验不符」"
else
  FAIL=$((FAIL + 1)); echo "  ❌ 坏传输时未点名「传输后校验不符」（读者无从判成因）" >&2
fi
if grep -q 'docker compose build' "$STUB_LOG"; then
  FAIL=$((FAIL + 1)); echo "  ❌ 坏传输仍进入了 compose build（坏产物零校验进生产）" >&2
else
  PASS=$((PASS + 1)); echo "  ✅ 坏传输未进入 compose build（坏产物零阻力进不了生产）"
fi
rm -rf "$STUB"

echo
if [ "$FAIL" -eq 0 ]; then
  echo "check-deploy-gate: 通过（$PASS 项）"
  exit 0
fi
echo "check-deploy-gate: 失败（通过 ${PASS}，失败 ${FAIL}）" >&2
exit 1
