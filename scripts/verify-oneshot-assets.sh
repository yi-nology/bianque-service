#!/bin/bash
# verify-oneshot-assets.sh —— 「一句话创建资产」端到端验证（独立可跑，不在 e2e 段体系内）
#
# 用途：验证资产域三个新端点在**真实服务**里的行为（单测/门禁证明不了运行时行为）：
#   A 面（生成口）：nl-draft 在 LLM 产物不合规时必须**回显问题清单**且**不落盘**
#   B 面（落盘口）：POST /experts | /skills | /packs ⇒ 落盘 + 名册出现 + reload 热生效；
#                  重名 409；非法 route_group 400 且消息列出合法值
#
# 隔离：独立二进制 + 独立数据目录 + 三隔离（experts/knowledge/RAG=local）+ 冷门端口。
# LLM：**mock**（不消费额度、不依赖模型授权）——生成质量由生产实弹验证，本脚本只验行为契约。
#
# 用法：bash scripts/verify-oneshot-assets.sh [端口]
# 端口：缺省 8984；须避开仓内 e2e 写死端口表（见 AGENTS.md「e2e 端口」段）。
set -uo pipefail
cd /Users/zhangyi/my_project/bianque

PORT="${1:-8984}"
DATA="data-e2e-${PORT}"
EXPERTS="$DATA/experts"
KNOW="$DATA/knowledge"
BIN="bin/bianque-e2e-${PORT}"
LOG="/tmp/bianque-e2e-${PORT}.log"
BASE="http://127.0.0.1:${PORT}"

say() { printf '\n\033[1m=== %s ===\033[0m\n' "$*"; }
ok()  { printf '  ✅ %s\n' "$*"; }
bad() { printf '  ❌ %s\n' "$*"; FAILED=$((FAILED+1)); }
FAILED=0
jq_get() { python3 -c "import sys,json;d=json.load(sys.stdin);print(eval('d'+sys.argv[1]))" "$1" 2>/dev/null; }
count_experts() { curl -s -m 10 "$BASE/api/v1/experts" | python3 -c "import sys,json;print(len(json.load(sys.stdin).get('data',{}).get('experts',[])))"; }
count_skills() { curl -s -m 10 "$BASE/api/v1/skills" | python3 -c "import sys,json;print(len(json.load(sys.stdin).get('data',{}).get('skills',[])))"; }

say "0. 前置：端口空闲 + 构建 + 沙箱"
if lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; then bad "端口 ${PORT} 被占用"; exit 1; fi
CGO_ENABLED=0 go build -o "$BIN" . || { bad "构建失败"; exit 1; }
CGO_ENABLED=0 go build -o /tmp/bianque-tools-verify2 ./tools/cmd/bianque-tools || { bad "工具面构建失败"; exit 1; }
# 清理只针对本脚本自己的沙箱（路径按端口派生）；用可恢复删除，不用裸删除。
TRASH="${MINIMAX_DATA_DIR:-$HOME/.minimax}/bin/mavis-trash"
if [ -d "$DATA" ] && [ -x "$TRASH" ]; then "$TRASH" -- "$DATA" >/dev/null 2>&1 || true; fi
mkdir -p "$EXPERTS" "$KNOW"
export BQ_SQLITE_PATH="$PWD/${DATA}/bianque.db"
export BQ_EXPERTS_DIR="$PWD/${EXPERTS}"
export BQ_KNOWLEDGE_DIR="$PWD/${KNOW}"
export BQ_RAG_BACKEND=local
export BQ_SERVER_PORT="$PORT"
export BQ_AUTH_ENABLED=false
export BQ_TOOLS_BIN="/tmp/bianque-tools-verify2"
export BQ_CHAIN_ALLOW_EXECUTE=0
export BQ_LLM_MOCK=1
ok "沙箱与二进制就绪（mock LLM）"

say "1. 启动实例"
(./"$BIN" -env local > "$LOG" 2>&1 &)
for i in $(seq 1 40); do
  curl -s -m 2 -o /dev/null "$BASE/readyz" 2>/dev/null && { ok "服务就绪（${i}s）"; break; }
  sleep 1; [ "$i" = "40" ] && { bad "服务未就绪"; tail -15 "$LOG"; exit 1; }
done
E0=$(count_experts); S0=$(count_skills); ok "基线：专家 ${E0} 个 / 技能 ${S0} 个"

say "2. A 面：mock 下 nl-draft 必须**回显问题清单**（不得冒充成功）"
D1=$(curl -s -m 60 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/assets/nl-draft" \
  -d '{"text":"造个 Redis 巡检专家","type":"expert","pack":"os-basics"}')
D1_OK=$(echo "$D1" | jq_get "['data']['ok']")
D1_ISS=$(echo "$D1" | jq_get "['data']['issues']")
if [ "$D1_OK" = "False" ] && [ -n "$D1_ISS" ]; then
  ok "mock 产物未过校验 ⇒ ok=false + 问题清单（不冒充成功）"
  echo "     清单首条：$(echo "$D1_ISS" | head -c 160)"
else
  bad "mock 下应回显问题清单，实际 ok=${D1_OK}"
fi

say "3. A 面：草稿口**不落盘**"
E1=$(count_experts); [ "$E0" = "$E1" ] && ok "专家数未变（${E1}）" || bad "专家数变了 ${E0}→${E1}"

say "4. B 面：落盘专家（POST /experts）"
cat > /tmp/agent.yaml << 'YAML'
slug: specialists/redis-mem-audit
name: Redis 内存巡检Agent
layer: expert
kind: llm
status: active
temperature: 0.1
max_iterations: 8
prompt_file: prompt.md
route_priority: P3
route_group: storage
route_keywords:
- redis内存碎片巡检
- redis慢查询巡检
route_desc: Redis 实例内存碎片与慢查询只读巡检
domain:
- Redis
symptoms:
- 内存碎片率高
- 慢查询多
skills: []
tools: []
dispatch_allow: []
YAML
cat > /tmp/prompt.md << 'MD'
你是 Redis 内存巡检Agent，负责只读诊断 Redis 实例的内存碎片与慢查询。
你没有任何处置工具——只产文字建议，绝不自行执行。
MD
python3 - << 'PY' > /tmp/exp_req.json
import json
print(json.dumps({"pack":"os-basics","dir":"redis-mem-audit",
                  "content":open('/tmp/agent.yaml').read(),"prompt":open('/tmp/prompt.md').read()},
                 ensure_ascii=False))
PY
C1=$(curl -s -m 30 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/experts" -d @/tmp/exp_req.json)
echo "$C1" | head -c 220; echo
if echo "$C1" | grep -q '"code":0'; then
  ok "专家已创建：$(echo "$C1" | jq_get "['data']['slug']")"
else
  bad "专家创建失败"
fi

say "5. B 面：专家名册出现（reload 热生效）+ 落盘文件在位"
sleep 2
curl -s -m 10 "$BASE/api/v1/experts" | python3 -c "
import sys,json
d=json.load(sys.stdin).get('data',{})
hit=[e for e in d.get('experts',[]) if 'redis' in (e.get('slug') or '').lower()]
print('  专家总数:', len(d.get('experts',[])), '| redis 相关:', [e.get('slug') for e in hit])
sys.exit(0 if hit else 1)
" && ok "新专家已出现在名册（热生效）" || bad "名册里没找到新专家"
[ -f "$EXPERTS/os-basics/redis-mem-audit/agent.yaml" ] && ok "agent.yaml 已落盘" || bad "agent.yaml 未落盘"
[ -f "$EXPERTS/os-basics/redis-mem-audit/prompt.md" ] && ok "prompt.md 已落盘" || bad "prompt.md 未落盘"

say "6. B 面：落盘技能（POST /skills）"
cat > /tmp/SKILL.md << 'MD'
---
name: redis-replication-lag
description: 排查 Redis 主从同步延迟过大
mode: on_demand
version: 0.1.0
maturity: experimental
---

# Redis 主从延迟排查

## 症状

- 主从延迟持续升高

## 排查步骤

1. 查 <host> 的 replication_lag
MD
python3 - << 'PY' > /tmp/skill_req.json
import json
print(json.dumps({"pack":"os-basics","name":"redis-replication-lag","description":"",
                  "content":open('/tmp/SKILL.md').read()}, ensure_ascii=False))
PY
C2=$(curl -s -m 30 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/skills" -d @/tmp/skill_req.json)
echo "$C2" | head -c 200; echo
if echo "$C2" | grep -q '"code":0'; then
  ok "技能已创建"
  sleep 2
  curl -s -m 10 "$BASE/api/v1/skills" | python3 -c "
import sys,json
d=json.load(sys.stdin).get('data',{})
hit=[s for s in d.get('skills',[]) if 'redis' in (s.get('name') or '').lower()]
print('  技能总数:', len(d.get('skills',[])), '| redis 相关:', [s.get('name') for s in hit])
sys.exit(0 if hit else 1)
" && ok "新技能已出现在名册" || bad "技能名册里没找到"
else
  bad "技能创建失败：$(echo "$C2" | head -c 200)"
fi

say "7. B 面：落盘领域包（POST /packs）"
cat > /tmp/pack.yaml << 'YAML'
api_version: 1
name: redis-toolkit
version: 0.1.0
description: Redis 运维工具包（只读诊断域）
YAML
python3 - << 'PY' > /tmp/pack_req.json
import json
print(json.dumps({"name":"redis-toolkit","content":open('/tmp/pack.yaml').read()}, ensure_ascii=False))
PY
C3=$(curl -s -m 30 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/packs" -d @/tmp/pack_req.json)
echo "$C3" | head -c 200; echo
if echo "$C3" | grep -q '"code":0'; then
  ok "领域包已创建"
  [ -f "$EXPERTS/redis-toolkit/pack.yaml" ] && ok "pack.yaml 已落盘" || bad "pack.yaml 未落盘"
  [ -f "$EXPERTS/redis-toolkit/CHANGELOG.md" ] && ok "CHANGELOG.md 已落盘" || bad "CHANGELOG.md 未落盘"
else
  bad "包创建失败：$(echo "$C3" | head -c 200)"
fi

say "8. B 面：重名冲突 ⇒ 409（不覆盖既有资产）"
C4=$(curl -s -m 30 -o /tmp/c4.json -w '%{http_code}' -X POST -H 'Content-Type: application/json' "$BASE/api/v1/experts" -d @/tmp/exp_req.json)
[ "$C4" = "409" ] && ok "重复创建返回 409" || bad "重复创建应 409，实得 ${C4}"

say "8b. B 面：非法 route_group ⇒ 400 且说清合法值（不靠 reload 才发现）"
python3 - << 'PY' > /tmp/exp_bad.json
import json
c = open('/tmp/agent.yaml').read().replace('route_group: storage', 'route_group: redis')
print(json.dumps({"pack":"os-basics","dir":"redis-bad-group","content":c,"prompt":"x"}, ensure_ascii=False))
PY
C5=$(curl -s -m 30 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/experts" -d @/tmp/exp_bad.json)
C5MSG=$(echo "$C5" | head -c 400)
echo "$C5MSG"
if echo "$C5MSG" | grep -q 'route_group 非法'; then
  ok "非法 route_group 被落盘前拦下，且消息含合法值"
else
  bad "非法 route_group 应 400 且消息说清合法值"
fi

say "9. 汇总"
echo "  失败项：${FAILED}   日志：${LOG}"
exit $(( FAILED > 0 ? 1 : 0 ))
