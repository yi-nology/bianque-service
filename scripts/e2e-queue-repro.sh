#!/bin/bash
# A39/A70 排队语义定点复现（批次三十六回归排查用）：隔离端口 8939，只跑注入-结算窗口。
set -u
cd "$(dirname "$0")/.." || exit 1
ROOT=$(pwd)
PORT=8939
BASE="http://127.0.0.1:${PORT}"
E2E_BIN="bin/bianque-e2e-$PORT"
E2E_DATA="data-e2e-$PORT"
export BQ_SQLITE_PATH="$ROOT/$E2E_DATA/bianque.db"
PASS=0; FAIL=0
pass() { echo "  ✅ $*"; PASS=$((PASS+1)); }
fail() { echo "  ❌ $*"; FAIL=$((FAIL+1)); }
trap 'pkill -f "$E2E_BIN" 2>/dev/null' EXIT

jget() { python3 -c "
import sys,json,re
d=json.load(sys.stdin)
for k in '$1'.split('.'):
    m=re.match(r'^([A-Za-z_]*)\[(\d+)\]$',k)
    if m:
        d=(d[m.group(1)] if m.group(1) else d)[int(m.group(2))]
    else:
        d=(d or {}).get(k)
print('' if d is None else d)
" 2>/dev/null; }

create_session() {
  local body
  body=$(python3 -c "
import json,sys
print(json.dumps({'entry':sys.argv[1],'input':sys.argv[2],'host':'localhost'},ensure_ascii=False))" "$1" "$2")
  curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions" -d "$body" | jget "data.session_id"
}

pkill -f "$E2E_BIN" 2>/dev/null; kill_port() { lsof -ti:"$1" 2>/dev/null | xargs kill 2>/dev/null || true; }; kill_port "$PORT"
sleep 1; rm -rf "$E2E_DATA"; mkdir -p "$E2E_DATA"
export BQ_LLM_MOCK=1 BQ_LLM_MOCK_DELAY_MS=250 BQ_SERVER_PORT="$PORT"
go build -o "$E2E_BIN" . || { echo "build 失败"; exit 1; }
("./$E2E_BIN" -env local > /tmp/bianque-e2e-8939.log 2>&1 &)
for _ in $(seq 1 20); do curl -s -m 2 "$BASE/health" 2>/dev/null | grep -q '"status":"ok"' && break; sleep 1; done

# ── A39 语义：运行中注入排队→取消→结算 cancelled_by_user（连跑 5 次取成功率）
for i in 1 2 3 4 5; do
  SID=$(create_session "patrol" "变更前巡检")
  RUNNING=0
  for _ in $(seq 1 150); do
    [ "$(sqlite3 "$BQ_SQLITE_PATH" "SELECT status FROM bq_session WHERE session_id='$SID'")" = "running" ] && { RUNNING=1; break; }
    sleep 0.2
  done
  [ "$RUNNING" = "1" ] || { fail "#$i 未捕捉 running"; continue; }
  CODE=$(curl -s -m 5 -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions/$SID/input" -d '{"text":"取消前排队一句"}')
  sleep 0.3
  curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions/$SID/cancel" > /dev/null
  for _ in $(seq 1 30); do
    st=$(curl -s -m 5 "$BASE/api/v1/sessions/$SID" | jget "data.session.status")
    case "$st" in cancelled|succeeded|failed) break;; esac; sleep 2
  done
  ROW=$(sqlite3 "$BQ_SQLITE_PATH" "SELECT status||','||COALESCE(reason,'') FROM bq_session_input WHERE session_id='$SID' AND content='取消前排队一句'")
  case "$ROW" in
    cancelled,cancelled_by_user|consumed,*) pass "#$i 注入 http=$CODE 结算=$ROW" ;;
    *) fail "#$i 注入 http=$CODE 结算=[$ROW]" ;;
  esac
done

# ── A70 语义：运行中队列 GET 应见 admitted 条目（连跑 5 次）
for i in 1 2 3 4 5; do
  SID=$(create_session "incident" "系统出现内存OOM告警，排查一下")
  RUNNING=0
  for _ in $(seq 1 150); do
    [ "$(sqlite3 "$BQ_SQLITE_PATH" "SELECT status FROM bq_session WHERE session_id='$SID'")" = "running" ] && { RUNNING=1; break; }
    sleep 0.2
  done
  [ "$RUNNING" = "1" ] || { fail "Q#$i 未捕捉 running"; continue; }
  curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions/$SID/input" -d '{"text":"排队一"}' > /dev/null
  sleep 0.3
  curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions/$SID/input" -d '{"text":"排队二"}' > /dev/null
  sleep 0.3
  N=$(curl -s -m 5 "$BASE/api/v1/sessions/$SID/queue" | python3 -c 'import sys,json;d=json.load(sys.stdin)["data"];print(len(d.get("items") or []))' 2>/dev/null)
  [ "${N:-0}" -ge 1 ] 2>/dev/null && pass "Q#$i 队列可见 ${N} 条" || fail "Q#$i 队列为空"
  for _ in $(seq 1 45); do
    st=$(curl -s -m 5 "$BASE/api/v1/sessions/$SID" | jget "data.session.status")
    case "$st" in cancelled|succeeded|failed) break;; esac; sleep 2
  done
done

pkill -f "$E2E_BIN" 2>/dev/null
echo "定点复现：PASS=$PASS FAIL=$FAIL"
