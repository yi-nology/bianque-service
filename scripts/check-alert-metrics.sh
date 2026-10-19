#!/usr/bin/env bash
# 告警指标名一致性门禁：docs/ALERT_RULES.md 的告警规则引用的每个
# bianque_* 指标，必须在 internal/metrics 真实定义。
#
# 背景（2026-10-20 实弹）：本档有 3 条告警是**空壳**——
#   - `bianque_llm_breaker_open`：文档写漏了 `_total`，实际指标叫
#     `bianque_llm_breaker_opens_total`；
#   - `bianque_audit_forward_failed_total`：**指标根本不存在**；
#   - 就绪告警的抓取配置直抓 /readyz（JSON 非 Prometheus 格式）→ 抓不到数据。
# 三条的共同形态：**no data = no fire**，告警规则「已落」但**永不触发**——
# 比没有告警更坏（运维以为监控已覆盖）。文档当时还注「指标补点挂账」，等于
# 把空壳合法化了。
#
# 判据：
#   - 只扫告警表达式所在行（`expr:` 开头的 PromQL 行）——文档散文里提到指标名
#     的地方（如「见 SIEM_FORWARDING §5.3」的注记）不参与判定，否则误红；
#   - 只判 `bianque_` 前缀的指标名：`up{...}` / `probe_success{...}` 来自
#     Prometheus 自身与 blackbox_exporter，不是平台指标面；
#   - 指标定义集 = internal/metrics/*.go 里 `Name: "bianque_*"` 的全集
#     （指标名单源即 internal/metrics，与本档头部声明一致）。
#
# 退出码：0=通过；1=有引用了未定义的指标（逐条打印 指标名 + 引用行）。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

RULES="docs/ALERT_RULES.md"
METRICS_DIR="internal/metrics"

[ -f "$RULES" ] || { echo "alert-metrics-check: 找不到 $RULES" >&2; exit 1; }
[ -d "$METRICS_DIR" ] || { echo "alert-metrics-check: 找不到 $METRICS_DIR" >&2; exit 1; }

# 指标定义集（internal/metrics/*.go 的 Name: "bianque_*"）。
defined="$(grep -rhoE 'Name:[[:space:]]*"bianque_[a-z_]+"' "$METRICS_DIR"/*.go |
  sed -E 's/.*"(bianque_[a-z_]+)"/\1/' | sort -u)"
[ -n "$defined" ] || { echo "alert-metrics-check: 指标定义集为空（扫不到 $METRICS_DIR/*.go）" >&2; exit 1; }

RC=0
# 告警表达式行：形如 `        expr: <PromQL>`（缩进 + expr:）。
expr_lines="$(grep -nE '^[[:space:]]*expr:[[:space:]]' "$RULES" || true)"
[ -n "$expr_lines" ] || { echo "alert-metrics-check: 未扫到任何 expr 行（$RULES 结构变了？）" >&2; exit 1; }

while IFS= read -r line; do
  [ -z "$line" ] && continue
  lineno="${line%%:*}"
  body="${line#*:}"
  # 该行引用的所有 bianque_* 指标名（去重）。
  for m in $(printf '%s' "$body" | grep -oE 'bianque_[a-z_]+' | sort -u); do
    if ! printf '%s\n' "$defined" | grep -qxF "$m"; then
      echo "alert-metrics-check: 告警规则引用了未定义的指标 ${m}（${RULES}:${lineno}）" >&2
      RC=1
    fi
  done
done <<< "$expr_lines"

if [ "$RC" = "0" ]; then
  echo "alert-metrics-check: 通过（告警规则引用的指标全部在 $METRICS_DIR 有定义）"
fi
exit $RC
