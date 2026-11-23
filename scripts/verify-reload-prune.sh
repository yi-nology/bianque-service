#!/bin/bash
# verify-reload-prune.sh —— 批666 退役 core 包登记行「reload 自动清行」真实链路验证
# （独立可跑，不在 e2e 段体系内；模式照抄 verify-oneshot-assets.sh）。
#
# 用途：单测/门禁证明不了运行时行为——本脚本在**真实服务**里验：
#   A 面（boot fill）：experts/ 里放一个**当前二进制 seed 已不分发**的退役包
#     （obs-insight，内容从批661 删除前的 git 历史还原）⇒ 首启 SeedCore 按目录 fill 出登记行；
#   B 面（reload prune）：删掉该目录后 POST /experts/reload ⇒ 行当场清 +
#     warn 透出「已清除退役包登记行: obs-insight」+ /plugins/admin 不再列出。
#
# 隔离：独立二进制 + 独立数据目录 + 三隔离（experts/knowledge/RAG=local）+ 冷门端口；
# LLM=mock；BQ_AUTH_ENABLED=false（requireAdmin 在 Authn 关闭时放行，免登录面）。
#
# 用法：bash scripts/verify-reload-prune.sh [端口]
# 端口：缺省 8987；须避开仓内 e2e 写死端口表（见 AGENTS.md「e2e 端口」段）。
set -uo pipefail
cd "$(dirname "$0")/.."

PORT="${1:-8987}"
DATA="data-e2e-${PORT}"
EXPERTS="$DATA/experts"
KNOW="$DATA/knowledge"
BIN="bin/bianque-e2e-${PORT}"
LOG="/tmp/bianque-e2e-${PORT}.log"
BASE="http://127.0.0.1:${PORT}"
# 退役包还原源：批661 删除提交（50922f9b）的父提交——那时 obs-insight 还在内嵌 seed。
SRC_COMMIT="50922f9b^"
FAILED=0

say() { printf '\n\033[1m=== %s ===\033[0m\n' "$*"; }
ok()  { printf '  ✅ %s\n' "$*"; }
bad() { printf '  ❌ %s\n' "$*"; FAILED=$((FAILED+1)); }

say "0. 前置：端口空闲 + 构建 + 沙箱"
if lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; then bad "端口 ${PORT} 被占用"; exit 1; fi
CGO_ENABLED=0 go build -o "$BIN" . || { bad "构建失败"; exit 1; }
# 清理只针对本脚本自己的沙箱（路径按端口派生）。
rm -rf "$DATA"
mkdir -p "$EXPERTS" "$KNOW"
# 完整 seed 先铺底（_shared/agents.yaml 等）——init 落盘只对空目录生效，而本沙箱
# 非空（预放退役包），故手动铺底；铺底内容=当前 seed（13 包），恰好复刻「旧实例
# 形态」：在册包齐 + 额外一个当前二进制已不分发的退役包。
cp -R internal/agents/seed/. "$EXPERTS/" || { bad "seed 铺底失败"; exit 1; }
# 还原退役包九文件（git 历史只读还原，不碰仓内工作树）。
mkdir -p "$EXPERTS/obs-insight"
git archive "$SRC_COMMIT" internal/agents/seed/obs-insight | tar -x --strip-components=4 -C "$EXPERTS/obs-insight" \
  || { bad "退役包还原失败（$SRC_COMMIT:internal/agents/seed/obs-insight）"; exit 1; }
[ -f "$EXPERTS/obs-insight/pack.yaml" ] || { bad "还原后缺 pack.yaml"; exit 1; }
export BQ_SQLITE_PATH="$PWD/${DATA}/bianque.db"
export BQ_EXPERTS_DIR="$PWD/${EXPERTS}"
export BQ_KNOWLEDGE_DIR="$PWD/${KNOW}"
export BQ_RAG_BACKEND=local
export BQ_SERVER_PORT="$PORT"
export BQ_AUTH_ENABLED=false
export BQ_LLM_MOCK=1
ok "沙箱就绪（含退役包 obs-insight，mock LLM，鉴权关）"

say "1. 起服务（首启 boot：SeedCore 按目录 fill 登记行）"
: > "$LOG"
"$BIN" > "$LOG" 2>&1 &
SRV=$!
trap 'kill $SRV 2>/dev/null; wait $SRV 2>/dev/null' EXIT
for i in $(seq 1 60); do
  curl -s -m 2 -o /dev/null "$BASE/healthz" && break
  kill -0 $SRV 2>/dev/null || { bad "服务提前退出，日志尾：$(tail -3 "$LOG")"; exit 1; }
  sleep 1
done
curl -s -m 3 -o /dev/null "$BASE/healthz" || { bad "健康检查超时，日志尾：$(tail -5 "$LOG")"; exit 1; }
ok "服务已起（pid=${SRV}）"

say "2. A 面：boot fill —— 退役包目录在位时登记行应存在"
ADMIN=$(curl -s -m 10 "$BASE/api/v1/plugins/admin")
echo "$ADMIN" | grep -q '"name":"obs-insight"' \
  && ok "obs-insight 登记行已在（boot fill 按目录建行）" \
  || { bad "boot fill 未建行: ${ADMIN:0:300}"; }
echo "$ADMIN" | grep -q '"dir_present":true' || bad "dir_present 应为 true（目录在位）"

say "3. 删退役包目录（= 实例侧处置动作）"
rm -rf "$EXPERTS/obs-insight" || { bad "删目录失败"; exit 1; }
ok "experts/obs-insight 已删"

say "4. B 面：POST /experts/reload ⇒ 清行 + warn 透出"
RELOAD=$(curl -s -m 15 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/experts/reload" -d '{}')
echo "$RELOAD" | grep -q '"code":0' && ok "reload code=0" || bad "reload 非 0: ${RELOAD:0:300}"
echo "$RELOAD" | grep -q "已清除退役包登记行" && ok "warn 含「已清除退役包登记行」" || bad "缺清行 warn: ${RELOAD:0:400}"
echo "$RELOAD" | grep -q "obs-insight" && ok "warn 点名 obs-insight" || bad "warn 未点名包"

say "5. 复核：/plugins/admin 不再列出 obs-insight"
AFTER=$(curl -s -m 10 "$BASE/api/v1/plugins/admin")
if echo "$AFTER" | grep -q '"name":"obs-insight"'; then
  bad "行仍残留: ${AFTER:0:300}"
else
  ok "登记行已清（管理视图零 obs-insight）"
fi

say "6. 幂等：再 reload 一次不应重复清行（warn 消失、code 仍 0）"
RELOAD2=$(curl -s -m 15 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/experts/reload" -d '{}')
echo "$RELOAD2" | grep -q '"code":0' && ok "二次 reload code=0" || bad "二次 reload 非 0: ${RELOAD2:0:300}"
echo "$RELOAD2" | grep -q "已清除退役包登记行" && bad "二次仍报清行（应幂等零噪声）" || ok "二次无清行 warn（幂等）"

kill $SRV 2>/dev/null; wait $SRV 2>/dev/null; trap - EXIT
say "结果"
if [ "$FAILED" -eq 0 ]; then
  echo "  ✅ 全部通过（boot fill / reload prune / 幂等）"
  rm -rf "$DATA" "$BIN"
  exit 0
else
  echo "  ❌ $FAILED 项失败；沙箱与日志保留：$DATA / $LOG"
  exit 1
fi
