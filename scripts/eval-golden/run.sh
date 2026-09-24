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
OUT="scripts/eval-golden/out/$(date +%Y%m%d-%H%M%S)"
CASES="scripts/eval-golden/cases.tsv"
TIMEOUT_PER_CASE="${BQ_EVAL_TIMEOUT:-900}"   # 真实链路一轮 fault chain 5min+（实测 2026-09-19），300s 必超时

[ -f "$CASES" ] || { echo "缺 $CASES"; exit 1; }
[ "${OPENAI_API_KEY:-}${BAILIAN_API_KEY:-}" = "" ] && echo "⚠ 未见 OPENAI_API_KEY/BAILIAN_API_KEY——若 llm.api_key_env 另有指定请自行导出，否则将静默回退 mock（评测无效）"

pkill -f "$BIN" 2>/dev/null
mkdir -p "$DATA" "$OUT"
export BQ_SERVER_PORT="$PORT"
export BQ_SQLITE_PATH="$DATA/bianque.db"
unset BQ_LLM_MOCK
go build -o "$BIN" . || exit 1
("./$BIN" -env local > "$OUT/server.log" 2>&1 &)

for i in $(seq 1 40); do
  curl -s -m 2 "$BASE/health" | grep -q '"status":"ok"' && break
  sleep 1
done
curl -s -m 2 "$BASE/health" | grep -q '"status":"ok"' || { echo "服务未就绪（见 $OUT/server.log）"; exit 1; }
# 身份修复（2026-09-24）：auth.enabled=false 的实例仍受匿名提问配额（5 问/天）约束，
# 第 6 条起全部 create-failed——mint admin token（admin 配额豁免）带身份调用。
EVAL_TOK=$(./"$BIN" -env local -mint eval-runner 2>/dev/null | tail -1)
[ -n "$EVAL_TOK" ] || { echo "mint 失败"; exit 1; }
echo "服务就绪 :${PORT}，报告目录 $OUT"

summary="$OUT/summary.csv"
echo "id,status,session_id,case_id" > "$summary"

tail -n +2 "$CASES" | while IFS=$'\t' read -r id entry host input hint; do
  [ -n "$id" ] || continue
  resp=$(curl -s -m 10 -X POST -H 'Content-Type: application/json' -H "Authorization: Bearer $EVAL_TOK" "$BASE/api/v1/sessions" \
    -d "$(python3 -c 'import json,sys;print(json.dumps({"entry":sys.argv[1],"input":sys.argv[2],"host":sys.argv[3]}))' "$entry" "$input" "$host")")
  sid=$(echo "$resp" | python3 -c 'import sys,json;
try: print(json.load(sys.stdin)["data"]["session_id"])
except Exception: print("")')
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
  items=json.load(sys.stdin)['data'].get('approvals') or []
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
