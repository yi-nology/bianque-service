#!/usr/bin/env bash
# 金标准评测 runner（真实 LLM，花钱）：20 条运维工单逐条建会话 → 等终态 → 抓报告。
# 用法：
#   export OPENAI_API_KEY=sk-...            # 或 etc llm.api_key_env 指定的 key 名
#   export BQ_TOOLS_BIN=.../bianque-tools-<os>-<arch>   # 工具面二进制（可选，缺失=工具面降级）
#   ./scripts/eval-golden/run.sh            # 结果落 scripts/eval-golden/out/<ts>/
# 端口/库均隔离（BQ_EVAL_PORT，data-eval/），不影响 8900 用户实例。评分见 score.md。
set -uo pipefail
cd "$(dirname "$0")/../.."

PORT="${BQ_EVAL_PORT:-8946}"
BASE="http://127.0.0.1:$PORT"
BIN="bin/bianque-eval"
DATA="data-eval"
# 断点续跑（2026-09-24）：受限沙箱会收割 >15min 的后台任务，整轮 20 工单跑不完——
# BQ_EVAL_OUT 指向既有目录即续跑模式（summary 已有 id 跳过），分多个后台块接力。
OUT="${BQ_EVAL_OUT:-scripts/eval-golden/out/$(date +%Y%m%d-%H%M%S)}"
CASES="scripts/eval-golden/cases.tsv"
TIMEOUT_PER_CASE="${BQ_EVAL_TIMEOUT:-1800}"  # 真实链路预算（实测 2026-09-24：docker-restart 诊断段 85 次 LLM 调用约 18 分钟，审批 30min TTL——900s 会在审批出现前耗尽，当时口径 5min 已两度过时）

[ -f "$CASES" ] || { echo "缺 $CASES"; exit 1; }
[ "${OPENAI_API_KEY:-}${BAILIAN_API_KEY:-}" = "" ] && echo "⚠ 未见 OPENAI_API_KEY/BAILIAN_API_KEY——若 llm.api_key_env 另有指定请自行导出，否则将静默回退 mock（评测无效）"

pkill -f "$BIN" 2>/dev/null
mkdir -p "$DATA" "$OUT"
export BQ_SERVER_PORT="$PORT"
export BQ_SQLITE_PATH="$DATA/bianque.db"
unset BQ_LLM_MOCK
# 身份修复（2026-09-24）：auth.enabled=false 的实例仍受匿名提问配额（5 问/天）约束，
# 第 6 条起全部 create-failed。配额覆盖走自生成 etc/config-eval.yaml（config-local +
# anon_quota 放大；-mint admin token 不可行——auth 关闭时 Bearer 不被解析）。
# A76 同款文本生成机制；勿把 anon_quota 写回 config-local（A76 生成器会撞重复键）。
# 引导顺序修复（2026-09-24 续）：生成必须在二进制启动前——-env eval 依赖此文件，
# 原先放在健康检查之后，文件一旦被清（部署侧随手清理 etc/ 即可触发）首轮必挂且
# 永远走不到生成步（实弹：20260924-150937 服务未就绪）。
python3 -c '
import re
src = open("etc/config-local.yaml", encoding="utf-8").read()
head, sep, tail = src.partition("\nauth:\n")
assert sep, "config-local 缺 auth 段，eval 前置假设漂移"
tail = re.sub(r"\n[ \t]*anon_quota:\n(\n|[ \t].*\n|\n)*", "\n", tail, count=1)
quota = "  anon_quota:\n    daily_questions: 9999\n    ip_daily: 9999\n"
open("etc/config-eval.yaml", "w", encoding="utf-8").write(head + sep + quota + tail)
'
curl -s -m 2 "$BASE/health" | grep -q '"status":"ok"' && echo "⚠ 8946 仍有存活实例（本轮跑在旧配置上）"
go build -o "$BIN" . || exit 1
("./$BIN" -env eval > "$OUT/server.log" 2>&1 &)

for i in $(seq 1 40); do
  curl -s -m 2 "$BASE/health" | grep -q '"status":"ok"' && break
  sleep 1
done
curl -s -m 2 "$BASE/health" | grep -q '"status":"ok"' || { echo "服务未就绪（见 $OUT/server.log）"; exit 1; }
echo "服务就绪 :${PORT}，报告目录 $OUT"

summary="$OUT/summary.csv"
# 续跑模式保留既有 summary（断点跳过依据）；新目录才写表头
[ -f "$summary" ] || echo "id,status,session_id,case_id" > "$summary"

tail -n +2 "$CASES" | while IFS=$'\t' read -r id entry host input hint; do
  [ -n "$id" ] || continue
  # EVAL_TOK 可缺省（2026-09-24 续）：eval 实例 auth 关闭，Bearer 不被解析；此前裸引
  # $EVAL_TOK 在 set -u 下未定义即炸（今早能跑纯靠操作 shell 残留变量，实弹两次）。
  resp=$(curl -s -m 10 -X POST -H 'Content-Type: application/json' -H "Authorization: Bearer ${EVAL_TOK:-}" "$BASE/api/v1/sessions" \
    -d "$(python3 -c 'import json,sys;print(json.dumps({"entry":sys.argv[1],"input":sys.argv[2],"host":sys.argv[3]}))' "$entry" "$input" "$host")")
  sid=$(echo "$resp" | python3 -c 'import sys,json;
try: print(json.load(sys.stdin)["data"]["session_id"])
except Exception: print("")')
  if grep -q "^$id," "$summary" 2>/dev/null; then
    echo "↷ $id 已有记录（断点续跑跳过）"; continue
  fi
  if [ -z "$sid" ]; then
    echo "$id,create-failed,,," >> "$summary"; echo "✗ $id 建会话失败"; continue
  fi
  status=""
  approved=0
  for _ in $(seq 1 "$TIMEOUT_PER_CASE"); do
    st=$(curl -s -m 3 "$BASE/api/v1/sessions/$sid" | python3 -c 'import sys,json;
try:
  d=json.load(sys.stdin)["data"]
  print((d.get("session") or d).get("status",""))
except Exception: print("")')
    # waiting_approval 自动批准（评测口径=评诊断质量，不评审批门；单工单最多批 3 次）
    if [ "$st" = "waiting_approval" ] && [ "$approved" -lt 3 ]; then
      aid=$(curl -s -m 3 "$BASE/api/v1/approvals?status=pending&limit=200" | python3 -c "import sys,json
try:
  # 端点键=items（2026-09-24 实弹：原误写 approvals → 自动批准从未生效，审批单
  # 过期 → 链停摆 → step_timeout 强制收敛 failed；docker-restart 两轮金标准超时根因）
  items=json.load(sys.stdin)['data'].get('items') or []
  print(next((a['approval_id'] for a in items if a.get('session_id')=='$sid'),''))
except Exception: print('')")
      if [ -n "$aid" ]; then
        curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/approvals/$aid/decide" \
          -d '{"decision":"approved","decision_note":"eval-golden 自动批准"}' > /dev/null
        approved=$((approved+1))
        echo "  · $id 审批单 $aid 已自动批准"
      fi
    fi
    case "$st" in succeeded|failed|timed_out|cancelled|needs_review) status="$st"; break;; esac
    sleep 2
  done
  status="${status:-pending-timeout}"
  case_id=$(curl -s -m 3 "$BASE/api/v1/sessions/$sid" | python3 -c 'import sys,json;
try:
  d=json.load(sys.stdin)["data"]
  print((d.get("session") or d).get("case_id") or "")
except Exception: print("")')
  if [ -n "$case_id" ]; then
    curl -s -m 10 "$BASE/api/v1/cases/$case_id/report" > "$OUT/$id.md"
  fi
  echo "$id,$status,$sid,$case_id" >> "$summary"
  echo "· $id → $status"
done

pkill -f "$BIN" 2>/dev/null
echo "完成。逐条报告：$OUT/*.md；汇总：$summary"
echo "下一步：对照 scripts/eval-golden/score.md 人工打分，归档为当轮基线。"
