#!/usr/bin/env bash
# check-deploy-preflight.sh — 发版**连通性预检**的判定面门禁（批次五百四十九）。
#
# 判据是**行为**，不是文本：直接 source 判定面、喂边界值、断言退出码与文案。
# 形态纪律：判定点抽在 scripts/lib/deploy-preflight.sh（纯函数），本脚本是它的
# 决策矩阵测试；deploy-215.sh 调同一入口（生产代码与测试走同一函数，
# 不复制判定逻辑——复制的判定会随脚本漂移）。
#
# 覆盖面（每条都对应一个真实踩过的形态）：
#   ① 全通 → 放行
#   ② 跳板不通 → 拦（成因=跳板，与「目标不可达」必须可分辨）
#   ③ 跳板通、目标 22 不通 → 拦（成因=目标主机/网段）
#   ④ 22 通但 ssh 失败（banner exchange）→ 拦 + 点名握手慢 + 给处置
#   ⑤ 22 通但 ssh 失败（Permission denied）→ 拦 + 点名认证被拒
#   ⑥ 22 通但 ssh 失败（未知文本）→ 拦 + 明说「未归类」（不许硬编成因）
#   ⑦ ssh 失败但 tcp 态=na → **不得**断言「22 端口已通」（把未知说成已知）
#   ⑧ 拦下时必须声明「未对服务器做任何改动」（读者要能判「是不是发了一半」）
#   ⑨ 放行时不得出现「未对服务器做任何改动」告警（静默放行也要有账，反向：噪音）
#   ⑩ 三态全 na（预检没跑起来）→ **不得**宣称「预检通过」（否则是假绿）
#   ⑪ 接线检查：deploy-215.sh 必须真的 source 判定面并调用它
#   ⑫ 接线检查：判定失败时 deploy-215.sh 必须**非零退出**（否则预检是摆设）
#   ⑬ **位置判据**：预检必须发生在**交叉编译之前**（本批缺陷本体：
#      不可达时先白烧 5 分钟构建窗口才失败）——判据 = 预检调用行号 < 编译行号
#   ⑭ 位置判据：预检必须发生在**任何远端改动之前**（备份/rsync/compose 之前）
#   ⑮ **行为级判据**：预检拦下时，deploy-215.sh 必须**在编译之前**退出
#      （stub 跑批：ssh 失败 ⇒ 断言 make release-standalone **未**被调用）
#      ——行号比较只是近似，这条才是真证明。
#
# 退出码：0=通过；1=有判据被违反。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LIB="$ROOT/scripts/lib/deploy-preflight.sh"
DEPLOY="$ROOT/scripts/deploy-215.sh"

[ -f "$LIB" ] || { echo "check-deploy-preflight: 找不到判定面 $LIB" >&2; exit 1; }
# shellcheck source=scripts/lib/deploy-preflight.sh
source "$LIB"

PASS=0
FAIL=0

# expect <期望退出码> <用例名> <跳板态> <tcp态> <ssh态> [原始输出]
expect() {
  local want="$1" name="$2"
  shift 2
  local out rc
  out="$(deploy_preflight_verdict "$@" 2>&1)"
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

# has <文案片段> <用例名> <输出> — 对某次判定的输出断言「包含某文案」
has() {
  local needle="$1" name="$2" out="$3"
  if printf '%s' "$out" | grep -qF "$needle"; then
    PASS=$((PASS + 1)); echo "  ✅ $name"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ ${name}（缺文案：${needle}）" >&2
  fi
}

# hasnt <文案片段> <用例名> <输出> — 断言「**不**包含某文案」
hasnt() {
  local needle="$1" name="$2" out="$3"
  if printf '%s' "$out" | grep -qF "$needle"; then
    FAIL=$((FAIL + 1)); echo "  ❌ ${name}（不该出现：${needle}）" >&2
  else
    PASS=$((PASS + 1)); echo "  ✅ $name"
  fi
}

echo "── 判定面决策矩阵 ──"
expect 0 "① 全通"                       ok ok ok
expect 1 "② 跳板不通"                   fail ok ok
expect 1 "③ 目标 22 不通"                ok fail ok
expect 1 "④ 22 通但 ssh 失败（banner）"   ok ok fail "Connection timed out during banner exchange"
expect 1 "⑤ 22 通但 ssh 失败（认证）"     ok ok fail "Permission denied (publickey)."
expect 1 "⑥ 22 通但 ssh 失败（未知）"     ok ok fail "some entirely new failure mode"
# na 三态：无法判定 ≠ 通过，但也不该被当成「不通」硬编成因
expect 0 "⑦ na/na/na 全不可判定 → 不拦"    na na na

echo "── 成因可分辨（不同成因必须给出不同措辞）──"
out_jump="$(deploy_preflight_verdict fail ok ok 2>&1)"
out_tcp="$(deploy_preflight_verdict ok fail ok 2>&1)"
has "跳板不可达" "② 跳板不通 → 文案点名跳板" "$out_jump"
has "目标 22 端口不可达" "③ 目标不通 → 文案点名目标" "$out_tcp"
hasnt "跳板不可达" "③ 目标不通 → 不得误报跳板" "$out_tcp"
hasnt "目标 22 端口不可达" "② 跳板不通 → 不得误报目标" "$out_jump"

out_banner="$(deploy_preflight_verdict ok ok fail "Connection timed out during banner exchange" 2>&1)"
out_auth="$(deploy_preflight_verdict ok ok fail "Permission denied (publickey)." 2>&1)"
out_unknown="$(deploy_preflight_verdict ok ok fail "some entirely new failure mode" 2>&1)"
has "握手慢" "④ banner → 点名握手慢" "$out_banner"
has "认证被拒" "⑤ Permission denied → 点名认证被拒" "$out_auth"
has "未归类" "⑥ 未知形态 → 明说未归类" "$out_unknown"
hasnt "握手慢" "⑥ 未知形态 → 不得硬编成因" "$out_unknown"
hasnt "认证被拒" "⑥ 未知形态 → 不得硬编成因(2)" "$out_unknown"

echo "── 诚实性（na 不得断言「已通」）──"
out_na="$(deploy_preflight_verdict ok na fail "Connection timed out during banner exchange" 2>&1)"
hasnt "22 端口已通" "⑦ tcp=na → 不得断言 22 已通" "$out_na"
has "未能单独判定" "⑦ tcp=na → 明说未能判定" "$out_na"
# 三态全 na = 预检根本没跑起来 ⇒ 不得宣称「通过」（否则是假绿）
out_allna="$(deploy_preflight_verdict na na na 2>&1)"
hasnt "预检通过" "⑩ 全 na → 不得宣称预检通过" "$out_allna"
has "未能判定" "⑩ 全 na → 明说未能判定" "$out_allna"

echo "── 留痕（读者要能判「是不是发了一半」）──"
has "未对服务器做任何改动" "⑧ 拦下时声明未改服务器" "$out_tcp"
out_ok="$(deploy_preflight_verdict ok ok ok 2>&1)"
hasnt "未对服务器做任何改动" "⑨ 放行时不出现未改告警" "$out_ok"
has "预检通过" "⑨ 放行时明确说通过" "$out_ok"

echo "── 接线检查（判定面必须被 deploy-215.sh 真正使用）──"
if [ ! -f "$DEPLOY" ]; then
  echo "  ❌ 找不到 $DEPLOY" >&2
  FAIL=$((FAIL + 1))
else
  if grep -q "deploy_preflight_verdict" "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 调用了判定面 deploy_preflight_verdict"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 未调用判定面 deploy_preflight_verdict" >&2
  fi
  if grep -q "scripts/lib/deploy-preflight.sh" "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 引用了判定面文件"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 未引用判定面文件" >&2
  fi
  # 调用之后必须存在「判定失败即非零退出」的路径（否则预检是摆设）。
  if grep -q "deploy_preflight_verdict" "$DEPLOY" && \
     awk '/deploy_preflight_verdict/{f=1} f&&/exit 1/{found=1} END{exit !found}' "$DEPLOY"; then
    PASS=$((PASS + 1)); echo "  ✅ deploy-215.sh 在预检失败时有 exit 1 路径"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ deploy-215.sh 预检失败后无非零退出路径（摆设）" >&2
  fi

  echo "── 位置判据（预检必须在白烧窗口之前）──"
  # ⭐ 本批缺陷本体：不可达时先花约 5 分钟交叉编译，才在远端备份处失败。
  #   判据 = 预检调用行号 < 交叉编译行号。真正的行为级证明在下面的 ⑮。
  pf_line="$(grep -n 'deploy_preflight_verdict' "$DEPLOY" | head -1 | cut -d: -f1)"
  build_line="$(grep -n 'make release-standalone' "$DEPLOY" | head -1 | cut -d: -f1)"
  if [ -n "$pf_line" ] && [ -n "$build_line" ] && [ "$pf_line" -lt "$build_line" ]; then
    PASS=$((PASS + 1)); echo "  ✅ 预检（行 ${pf_line}）在交叉编译（行 ${build_line}）之前"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 预检未排在交叉编译之前（预检行=${pf_line:-无} 编译行=${build_line:-无}）——不可达时会白烧构建窗口" >&2
  fi
  # 预检必须早于**任何远端改动**（备份现役 / rsync / compose）。
  first_mutate_line="$(grep -nE '备份现役|rsync -z|docker compose build|docker compose up' "$DEPLOY" | head -1 | cut -d: -f1)"
  if [ -n "$pf_line" ] && [ -n "$first_mutate_line" ] && [ "$pf_line" -lt "$first_mutate_line" ]; then
    PASS=$((PASS + 1)); echo "  ✅ 预检（行 ${pf_line}）在首个远端改动（行 ${first_mutate_line}）之前"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 预检未排在远端改动之前（预检行=${pf_line:-无} 远端改动行=${first_mutate_line:-无}）" >&2
  fi

  echo "── 行为级判据（预检拦下 ⇒ 编译不得被调用）──"
  # ⭐ 行号比较只是**近似**（代码可能被重排而语义不变）。这条是真证明：
  #   stub 让 ssh 失败 ⇒ 预检必须拦下 ⇒ deploy-215.sh 必须**在 make release-standalone
  #   之前**退出 ⇒ 编译不得被调用。这正是本批要消灭的「白烧 5 分钟构建窗口」。
  STUB="$(mktemp -d)"
  mkdir -p "$STUB/bin"
  : > "$STUB/calls.log"
  cat > "$STUB/bin/make" <<'STUBEOF'
#!/usr/bin/env bash
echo "make $*" >> "$STUB_LOG"
exit 0
STUBEOF
  cat > "$STUB/bin/ssh" <<'STUBEOF'
#!/usr/bin/env bash
echo "ssh $*" >> "$STUB_LOG"
# NOTE: ssh -G is a LOCAL config dump (prints effective options), it connects to nothing.
# If the stub fails it, deploy-215.sh reads an empty EFFECTIVE_JUMP => the preflight takes
# the no-jump branch => attribution drifts (unfaithful stub => the gate tests a fake).
case "$*" in
  -G|*" -G "*) exit 0 ;;
  *"banner exchange"*) echo "Connection timed out during banner exchange" >&2; exit 255 ;;
esac
exit 255
STUBEOF
  cat > "$STUB/bin/nc" <<'STUBEOF'
#!/usr/bin/env bash
echo "nc $*" >> "$STUB_LOG"
exit 0
STUBEOF
  chmod +x "$STUB/bin"/* 2>/dev/null
  export STUB_LOG="$STUB/calls.log"
  pf_out="$(PATH="$STUB/bin:$PATH" \
    BQ_DEPLOY_REMOTE="preflight-test@127.0.0.1:1" \
    BQ_DEPLOY_DIR="$STUB/remote" \
    BQ_DEPLOY_DRAIN_TIMEOUT=0 \
    BQ_DEPLOY_CONNECT_TIMEOUT=5 \
    bash "$DEPLOY" 2>&1)"; pf_rc=$?
  if [ "$pf_rc" -ne 0 ]; then
    PASS=$((PASS + 1)); echo "  ✅ 目标不可达时 deploy-215.sh 非零退出（rc=${pf_rc}）"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 目标不可达时 deploy-215.sh 仍返回 0（预检形同虚设）" >&2
    printf '%s\n' "$pf_out" | tail -10 | sed 's/^/       /'
  fi
  if grep -q 'release-standalone' "$STUB_LOG"; then
    FAIL=$((FAIL + 1)); echo "  ❌ 预检拦下后**仍**调用了 make release-standalone（白烧构建窗口未消灭）" >&2
  else
    PASS=$((PASS + 1)); echo "  ✅ 预检拦下后未调用 make release-standalone（不白烧构建窗口）"
  fi
  if printf '%s' "$pf_out" | grep -q '未对服务器做任何改动'; then
    PASS=$((PASS + 1)); echo "  ✅ 拦下时输出声明了未对服务器做任何改动"
  else
    FAIL=$((FAIL + 1)); echo "  ❌ 拦下时未声明未对服务器做任何改动（读者无法判「是不是发了一半」）" >&2
  fi
  rm -rf "$STUB"
fi

echo
if [ "$FAIL" -eq 0 ]; then
  echo "check-deploy-preflight: 通过（$PASS 项）"
  exit 0
fi
echo "check-deploy-preflight: 失败（通过 ${PASS}，失败 ${FAIL}）" >&2
exit 1
