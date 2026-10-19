#!/bin/bash
# e2e-expert-install.sh 专家级子集安装实弹验收（spec 2026-10-05-per-expert-install §7）——
# 沙盘实例（mock LLM/关鉴权/独立端口+数据目录，与 e2e-acceptance 同族隔离件）跑通：
#   experts 发现面 → 单专家安装/升级 → 登记面与血缘断言 → 整包双向互斥预检 →
#   pack-expert 出 zip → 卸载回净 → 整包安装放行。
# 用法：scripts/e2e-expert-install.sh（BQ_E2E_PORT 可覆盖，缺省 8977=外层安全区；
#       BQ_EXPERT_HUB_DIR 指定 hub 仓，缺省依次找仓旁 ../bianque-hub 与 ~/my_project/bianque-hub）
set -u
cd "$(dirname "$0")/.." || exit 1
ROOT=$(pwd)
PORT="${BQ_E2E_PORT:-8977}"
BASE="http://127.0.0.1:${PORT}"
E2E_BIN="bin/bianque-expert-e2e-$PORT"
E2E_DATA="data-expert-e2e-$PORT"
E2E_LOG="/tmp/bianque-expert-e2e-$PORT.log"
trap 'pkill -f "$E2E_BIN" 2>/dev/null' EXIT
PASS=0; FAIL=0
pass() { PASS=$((PASS+1)); echo "PASS $1"; }
fail() { FAIL=$((FAIL+1)); echo "FAIL $1"; }
summarize() { echo "-- 通过 $PASS / 失败 $FAIL"; [ "$FAIL" = 0 ]; }

HUB_DIR="${BQ_EXPERT_HUB_DIR:-}"
if [ -z "$HUB_DIR" ]; then
  for cand in "$ROOT/../bianque-hub" "$HOME/my_project/bianque-hub"; do
    if [ -d "$cand/packs" ]; then HUB_DIR="$cand"; break; fi
  done
fi
[ -n "$HUB_DIR" ] || { echo "FATAL: 找不到 hub 仓（设 BQ_EXPERT_HUB_DIR）"; exit 2; }
MINI="k8s-ops.k8s-workload-analyst"

# 沙盘启动：独立二进制+数据目录+端口；mock LLM/关鉴权（与主 e2e 同族，互不可见）
pkill -f "$E2E_BIN" 2>/dev/null
sleep 1
rm -rf "$E2E_DATA"
mkdir -p "$E2E_DATA/experts" "$E2E_DATA/knowledge"
export BQ_SQLITE_PATH="$ROOT/$E2E_DATA/bianque.db"
export BQ_EXPERTS_DIR="$ROOT/$E2E_DATA/experts"
export BQ_KNOWLEDGE_DIR="$ROOT/$E2E_DATA/knowledge"
export BQ_LLM_MOCK=1 BQ_LLM_MOCK_DELAY_MS=0
export BQ_SERVER_PORT="$PORT"
export BQ_AUTH_ENABLED=false BQ_AUTH_ISOLATION=false
export BQ_RAG_BACKEND=local
# 工具面二进制自愈（与主 e2e 同口径：config-local 经 ${BQ_TOOLS_BIN} 引用，缺了现场补）
export BQ_TOOLS_BIN="${BQ_TOOLS_BIN:-$ROOT/tools/dist/bianque-tools}"
[ -x "$ROOT/tools/dist/bianque-tools" ] || (cd "$ROOT/tools" && CGO_ENABLED=0 go build -o dist/bianque-tools ./cmd/bianque-tools)
go build -o "$E2E_BIN" . || { echo "FATAL: build 失败"; exit 2; }
(./"$E2E_BIN" -env local > "$E2E_LOG" 2>&1 &)

wait_health() {
  for _ in $(seq 1 30); do
    curl -s -m 2 "$BASE/health" 2>/dev/null | grep -q '"status":"ok"' && return 0
    sleep 1
  done
  return 1
}
if wait_health; then
  pass "沙盘服务健康 (port=$PORT, data=$E2E_DATA)"
else
  fail "服务健康"
  summarize
  exit 1
fi

MT="$ROOT/$E2E_BIN markettool"   # 复用已构建的主二进制（markettool 已是主二进制子命令）

# 1. 发现面：experts 子命令列专家+可安装性
if $MT experts --url "$HUB_DIR" --pack k8s-ops 2>/dev/null | grep -q "k8s-workload-analyst.*可独立安装"; then
  pass "experts 发现面：k8s-workload-analyst 标注可独立安装"
else
  fail "experts 发现面断言（见上）"
fi

# 2. 单专家安装（闭包派生→插件管线→登记+血缘+快照装配）
if out=$($MT install --url "$HUB_DIR" --pack k8s-ops --expert k8s-workload-analyst --api "$BASE" 2>&1); then
  pass "单专家安装命令成功"
else
  echo "$out" | head -5
  fail "单专家安装命令失败"
fi
ADMIN=$(curl -s -m 5 "$BASE/api/v1/plugins/admin")
echo "$ADMIN" | grep -q "\"name\":\"$MINI\"" && pass "登记面在册：$MINI" || fail "登记面缺 $MINI"
echo "$ADMIN" | grep -q '"derived_from":{"pack":"k8s-ops"' && pass "血缘视图：derived_from=k8s-ops" || fail "血缘视图缺失"
echo "$ADMIN" | grep "$MINI" | grep -q "imports/k8s-workload-analyst" && pass "快照装配：迷你包专家在列" || fail "快照未装配迷你包专家"

# 3. 升级=重跑同命令（探测登记面自动转 upgrade）
if out=$($MT install --url "$HUB_DIR" --pack k8s-ops --expert k8s-workload-analyst --api "$BASE" 2>&1); then
  echo "$out" | grep -q "升级" && pass "重复安装自动转升级" || pass "重复安装成功"
else
  echo "$out" | head -3
  fail "重复安装应成功"
fi

# 4. 双向互斥预检：迷你包在位装整包 → 拒绝
if out=$($MT install --url "$HUB_DIR" --pack k8s-ops --api "$BASE" 2>&1); then
  fail "整包安装应被互斥预检拒绝"
else
  echo "$out" | grep -q "互斥" && pass "整包安装被互斥预检拒绝" || { echo "$out" | head -3; fail "拒绝原因非互斥口径"; }
fi

# 5. pack-expert 出 zip（控制台上传路径）
ZOUT="$(mktemp -d)/mini.zip"
if $MT pack-expert --url "$HUB_DIR" --pack k8s-ops --expert k8s-workload-analyst --out "$ZOUT" >/dev/null 2>&1 && [ -s "$ZOUT" ]; then
  pass "pack-expert 出 zip 非空"
else
  fail "pack-expert 打包失败"
fi

# 5b. 按值上传通道（批次一百四十 G1）：--upload 现场 zip multipart 直传——远端/
#     容器部署免同机拷文件；迷你包在位→探测登记面自动转升级，同走原子管线。
if out=$($MT install --url "$HUB_DIR" --pack k8s-ops --expert k8s-workload-analyst --upload --api "$BASE" 2>&1); then
  echo "$out" | grep -q "升级" && pass "upload 通道：multipart 直传自动转升级" || pass "upload 通道：multipart 直传成功"
else
  echo "$out" | head -3
  fail "upload 通道直传失败"
fi

# 5c. 控制台同端点直传（curl -F 与控制台 postForm 同形态）：mini zip 升级走
#     /plugins/:name/upgrade multipart 分支。
if curl -s -m 60 -X POST "$BASE/api/v1/plugins/$MINI/upgrade" -F "file=@$ZOUT" | grep -q '"code":0'; then
  pass "控制台同端点 zip 直传升级（multipart）"
else
  fail "控制台同端点 zip 直传失败"
fi

# 5d. 主二进制子命令（批次一百四十二 G8）：markettool 随扁鹊二进制分发——沙盘
#     server 本体跑 `bianque markettool search`，部署机零工具链口径。
if "$ROOT/$E2E_BIN" markettool search --url "$HUB_DIR" k8s 2>/dev/null | grep -q "k8s-ops"; then
  pass "主二进制子命令：bianque markettool search"
else
  fail "主二进制子命令分发失败"
fi

# 5e. update 行动面（批次一百四十二 G5）：dry-run 出计划且不落安装。
if "$ROOT/$E2E_BIN" markettool update --url "$HUB_DIR" --api "$BASE" --dry-run 2>/dev/null | grep -qE "dry-run|没有可升级"; then
  pass "update dry-run 计划面"
else
  fail "update dry-run 失败"
fi

# 6. 卸载回净 + 整包放行
curl -s -m 10 -X POST "$BASE/api/v1/plugins/$MINI/uninstall" -H 'Content-Type: application/json' -d "{\"name\":\"$MINI\"}" >/dev/null
sleep 1
[ ! -d "$ROOT/$E2E_DATA/experts/$MINI" ] && pass "卸载后目录回净" || fail "卸载后目录残留"
curl -s -m 5 "$BASE/api/v1/plugins/admin" | grep -q "\"name\":\"$MINI\"" && fail "登记行残留" || pass "登记行回净"
if out=$($MT install --url "$HUB_DIR" --pack k8s-ops --api "$BASE" 2>&1); then
  pass "互斥解除后整包安装放行"
else
  echo "$out" | head -3
  fail "整包安装应放行"
fi

summarize
