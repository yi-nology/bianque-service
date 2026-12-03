#!/usr/bin/env bash
# helm chart 静态验证（批次八十八）：lint + template 渲染断言——资源齐全、探针/挂载/
# 环境注入在位、ingress 开关生效。集群外可跑（不依赖集群连接）。
# 2026-12-03：chart 已入仓（deploy/helm/bianque，43 实弹修正快照）——优先用仓内
# chart；旧伞仓路径仅作兼容回退（拆仓期布局）。两处都不在位才显式跳过并留痕
#（与 probe-check 同款语义，不装假绿）。
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1
CHART="deploy/helm/bianque"
if [ ! -d "$CHART" ] && [ -d "../bianque/deploy/kubernetes/helm/bianque" ]; then
  CHART="../bianque/deploy/kubernetes/helm/bianque"
fi
PASS=0; FAIL=0
pass() { echo "  ✅ $*"; PASS=$((PASS+1)); }
fail() { echo "  ❌ $*"; FAIL=$((FAIL+1)); }

command -v helm >/dev/null || { echo "helm 未安装，跳过 chart 验证"; exit 0; }

if [ ! -d "$CHART" ]; then
  echo "helm-verify: 伞仓 ../bianque 不在位——chart 归伞仓管，本环境跳过（不装假绿）" >&2
  exit 0
fi

echo "── helm lint"
helm lint "$CHART" >/dev/null && pass "lint 通过" || fail "lint 失败"

echo "── helm template（默认值）"
OUT=$(helm template bq "$CHART" 2>&1)
assert() { # $1=说明 $2=期望子串
  echo "$OUT" | grep -q "$2" && pass "$1" || fail "$1（缺: $2）"
}
assert "Deployment 在位" "kind: Deployment"
assert "Service 在位" "kind: Service"
assert "ConfigMap 在位" "kind: ConfigMap"
assert "Secret 在位" "kind: Secret"
assert "data PVC 在位" "kind: PersistentVolumeClaim"
assert "探针 health" "path: /health"
assert "-env helm 注入" '"-env", "helm"'
assert "BQ_SERVER_PORT 注入" "BQ_SERVER_PORT"
assert "config 挂载 /app/etc" "mountPath: /app/etc"
assert "data 挂载" "mountPath: /app/data"
echo "$OUT" | grep -q "kind: Ingress" && fail "默认 ingress 应关闭" || pass "默认无 Ingress"

echo "── helm template（ingress 开 + 已有 PVC）"
OUT2=$(helm template bq "$CHART" --set ingress.enabled=true --set ingress.host=bq.example.com \
  --set storage.existingClaim=my-data --set experts.existingClaim=my-experts 2>&1)
echo "$OUT2" | grep -q "kind: Ingress" && pass "ingress 开关生效" || fail "Ingress 未渲染"
echo "$OUT2" | grep -q "bq.example.com" && pass "ingress host 透传" || fail "host 缺失"
echo "$OUT2" | grep -q "claimName: my-data" && pass "已有 PVC 引用" || fail "existingClaim 未生效"
if echo "$OUT2" | grep -q "kind: PersistentVolumeClaim"; then fail "existingClaim 下不应再建 PVC"; else pass "existingClaim 下零新建 PVC"; fi

echo "── helm template（密钥面）"
OUT3=$(helm template bq "$CHART" --set bianque.openaiApiKey=sk-x --set bianque.jwtSecret=jwt-y \
  --set bianque.extraEnvSecretKeys.MY_KEY=v1 2>&1)
for kv in "OPENAI_API_KEY" "BQ_JWT_SECRET" "MY_KEY"; do
  echo "$OUT3" | grep -q "$kv" && pass "Secret 含 $kv" || fail "Secret 缺 $kv"
done

echo "═══ helm-verify：PASS=$PASS FAIL=$FAIL ═══"
[ "$FAIL" = "0" ]
