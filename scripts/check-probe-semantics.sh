#!/usr/bin/env bash
# 探针语义一致性门禁：自动重启/流量准入类探针**不得**指向 /health 深检。
#
# 背景（2026-10-20 实弹）：compose 的 healthcheck 此前用 /health——那是**深检**
# （含 MCP 工具面自检 + url server 探活），依赖一挂它就 503 → compose 判
# unhealthy → `restart: unless-stopped` 把平台重启掉。即「把依赖故障放大成
# 平台故障」。compose 侧已改 /readyz，k8s chart 早已是 liveness=/healthz +
# readiness=/readyz——但**没有任何门禁**防它回涨，改回 /health 时 CI 一声不响。
#
# 判据（只管自动探针，不管人工诊断面）：
#   - 范围：deploy/ 下的 Dockerfile*、docker-compose*.yml、helm chart 的
#     templates/*.yaml。**不含 md 文档**——README 里的 `curl :8900/health` 是
#     人工诊断面（深检本来就是给这个用的），不是探针。
#   - 形态 A（URL）：指向平台端口 8900 的探针路径不得是 /health（/healthz 放行）。
#   - 形态 B（k8s path）：livenessProbe/readinessProbe 的 path 不得是 /health。
#   - 平台探针端口固定 8900；observability 栈自带服务（grafana/prometheus 的
#     自己的 /api/public/health）不在范围内——它们不是本平台。
#
# 退出码：0=通过；1=有违规（逐条打印 文件:行号:内容）。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

# 扫描目标（glob 展开为空则跳过，不报错）。
# 批646 拆仓：kubernetes/ 迁往伞仓 bianque（../bianque/deploy/kubernetes）——
# 兄弟仓在位=一并扫描；不在位（如无伞仓的环境）=打印一行留痕，不算失败
# （compose 定义仍在本仓，探针判据面不静默缩小）。
targets=()
for pat in \
  "deploy/compose/Dockerfile*" \
  "deploy/compose/docker-compose*.yml" \
  "deploy/kubernetes/helm/*/templates/*.yaml" \
  "../bianque/deploy/kubernetes/helm/*/templates/*.yaml"; do
  # shellcheck disable=SC2206
  for f in ${pat}; do
    [ -f "$f" ] && targets+=("$f")
  done
done
UMBRELLA_CHARTS=0
for f in ../bianque/deploy/kubernetes/helm/*/templates/*.yaml; do
  [ -f "$f" ] && UMBRELLA_CHARTS=$((UMBRELLA_CHARTS+1))
done
if [ "${UMBRELLA_CHARTS}" -eq 0 ]; then
  echo "probe-check: 伞仓 ../bianque 不在位——k8s chart 探针面本轮未扫（拆仓后 chart 归伞仓管）" >&2
fi

if [ "${#targets[@]}" -eq 0 ]; then
  echo "probe-check: 未找到探针声明文件（范围：deploy/ 下 Dockerfile*、docker-compose*.yml、helm templates/*.yaml）" >&2
  exit 1
fi

RC=0
# 形态 A：URL 形态 —— :8900/health 后面不能再跟字母数字（放行 /healthz）。
# 形态 B：k8s path 形态 —— path: /health 精确（放行 /healthz /readyz）。
#
# 先剥注释再看（2026-10-20 实弹：首版直接 grep 全文件，把「/health 深检留给
# 人工诊断面」这类**说明性注释**也判成违规——门禁假红比没有门禁更糟，团队会
# 开始绕它）。剥离两形态：整行注释（# 开头）与行尾注释（# 之后）。
while IFS= read -r hit; do
  [ -z "$hit" ] && continue
  echo "probe-check: 探针指向 /health 深检：${hit}" >&2
  RC=1
done < <(
  for f in "${targets[@]}"; do
    sed -e 's/[[:space:]]#.*$//' -e '/^[[:space:]]*#/d' "$f" 2>/dev/null |
      grep -nE ':8900/health([^a-zA-Z0-9]|$)|path:[[:space:]]*/health([[:space:]]|$)' |
      sed "s|^|$f:|"
  done || true
)

if [ "$RC" = "0" ]; then
  echo "probe-check: 通过（扫描 ${#targets[@]} 个探针声明文件，自动探针无 /health 深检）"
fi
exit $RC
