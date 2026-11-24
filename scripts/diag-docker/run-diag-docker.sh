#!/usr/bin/env bash
# run-diag-docker.sh — 「扁鹊」诊断链路在真实 Linux 容器主机上的端到端实测。
#
# 目标：补上「真实主机上的诊断实测」这块证据（此前只有 mock 断言 + 一台生产真机）。
# 做法：起一个装了 openssh-server 的 Linux 容器当被诊断主机，注入真实故障，
#       起平台（mock 模式，不花 LLM 额度），走完整链路：
#       建 SSH 凭证 → 建诊断链（只读采集 + 人工闸门）→ 触发 → 审批 → 取证 → 清理。
#
# 关键设计（都是踩过的坑，勿随意改）：
#   1. 平台端口用 8977+（仓内 AGENTS.md 端口纪律：8900/8933 多会话并行会互踩）。
#   2. 平台二进制/数据目录/experts/knowledge 全部落沙盘，**绝不碰**本机 bin/bianque
#      用户实例与 data/、experts/、knowledge/。
#   3. HOME 指向沙盘 → ask-ops 的 known_hosts 落沙盘，不污染 ~/.ssh/known_hosts。
#   4. BQ_CREDENTIAL_KEY 必须给合法 32 字节 hex（否则平台启动即拒）——不设则平台
#      会在沙盘 data/ 下自动生成 credentials.key（也能跑，但密钥不可复现）。
#   5. 诊断链用「tool 节点」而非 LLM 节点：mock 模式的 mock 模型只回文本、**不发
#      tool call**，走 LLM 节点永远不会真的调 ask-ops。tool 节点是确定性直调
#      （internal/engine/scheduler/chain_nodes_basic.go:120 runToolNode）。
#   6. 平台侧读会话要用 admin token：链触发的会话 creator 记成 "user:"（auth 关闭
#      态 operator 为空），匿名 viewer 不是 admin → GET /sessions/:id 直接 403。
#
# 用法：
#   scripts/diag-docker/run-diag-docker.sh              # 完整跑一遍并自检
#   BQ_DIAG_SKIP_BUILD=1 scripts/diag-docker/run-diag-docker.sh   # 复用已构建二进制
#   BQ_DIAG_KEEP=1 scripts/diag-docker/run-diag-docker.sh         # 保留容器与沙盘（排障用）
#
# 退出码：0=全链路跑通且证据自检通过；非 0=某一步失败（见日志）。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

# ── 可调参数（默认值都避开仓内保留段）────────────────────────────────────────
SB="${BQ_DIAG_SANDBOX:-/tmp/bianque-diag-docker}"     # 沙盘根（临时产物全在这）
PORT="${BQ_DIAG_PORT:-8977}"                          # 平台 HTTP 端口（外层 8977+）
SSH_PORT="${BQ_DIAG_SSH_PORT:-22022}"                 # 容器 sshd 映射到宿主机的端口
CONTAINER="${BQ_DIAG_CONTAINER:-bianque-diag-target}"
IMAGE="${BQ_DIAG_IMAGE:-bianque-diag-target:local}"
HOST_ALIAS="${BQ_DIAG_HOST_ALIAS:-diagdocker}"        # 凭证实例名 == ask-ops 主机别名
ADMIN_PASSWORD="${BQ_DIAG_ADMIN_PASSWORD:-admin}"     # 与 etc/config-local.yaml 对齐
KEEP="${BQ_DIAG_KEEP:-0}"
SKIP_BUILD="${BQ_DIAG_SKIP_BUILD:-0}"

# 仓内 e2e 段内写死端口（AGENTS.md 记录）——撞上即 FATAL，不静默互踩。
RESERVED_PORTS="8934 8935 8936 8937 8938 8940 8942 8943 8962 8964 8965 8966 8970 8971 8972 8973 8974 8975 8976 8978 8979 18940 18944 18949"
for _rp in $RESERVED_PORTS; do
  if [ "$PORT" = "$_rp" ]; then
    echo "FATAL: 平台端口 ${PORT} 撞仓内 e2e 保留段（${RESERVED_PORTS}）——请换 8977+ 之外的号" >&2
    exit 2
  fi
done

BASE="http://127.0.0.1:${PORT}"
OUT="$SB/out"
LOG="$SB/logs"

say()  { printf '\n── %s\n' "$*"; }
info() { printf '   %s\n' "$*"; }
fail() { printf 'FATAL: %s\n' "$*" >&2; exit 1; }

# ── 清理（任何退出路径都回收自己起的东西，不碰本机其它实例）──────────────────
cleanup() {
  local rc=$?
  set +e
  if [ -f "$LOG/platform.pid" ]; then
    local pid; pid="$(cat "$LOG/platform.pid")"
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null
      for _ in 1 2 3 4 5; do kill -0 "$pid" 2>/dev/null || break; sleep 1; done
      kill -9 "$pid" 2>/dev/null
    fi
  fi
  # ask-ops / sysprobe 等 MCP 子进程是平台进程的子进程，随平台退出；这里兜底扫同沙盘路径。
  pkill -f "$SB/bin/bianque-tools" 2>/dev/null
  if [ "$KEEP" != "1" ]; then
    docker rm -f "$CONTAINER" >/dev/null 2>&1
  else
    info "BQ_DIAG_KEEP=1：容器 ${CONTAINER} 保留（docker rm -f ${CONTAINER} 可清）"
  fi
  if [ "$rc" -ne 0 ]; then
    echo "FAILED (rc=$rc)，日志：$LOG/platform.log" >&2
  fi
  exit $rc
}
trap cleanup EXIT INT TERM

# ── 0. 前置检查 ─────────────────────────────────────────────────────────────
say "0/9 前置检查"
command -v docker >/dev/null || fail "缺 docker"
command -v python3 >/dev/null || fail "缺 python3（拼 JSON 用）"
docker info >/dev/null 2>&1 || fail "docker daemon 不可用"
for p in "$PORT" "$SSH_PORT"; do
  if nc -z 127.0.0.1 "$p" 2>/dev/null; then fail "端口 $p 已被占用——换 BQ_DIAG_PORT / BQ_DIAG_SSH_PORT"; fi
done
# 沙盘数据目录每次重置（保证复跑确定性）；二进制目录保留（可跳过构建）。
rm -rf "$SB/data" "$SB/experts" "$SB/knowledge" "$SB/home" "$SB/ssh-config" "$SB/out" "$LOG"
mkdir -p "$SB"/{bin,home,ssh,ssh-config,data,experts,knowledge,logs,out,target}
info "沙盘=$SB  平台端口=$PORT  容器 ssh 端口=$SSH_PORT  被诊断主机别名=$HOST_ALIAS"

# ── 1. 构建二进制（工具面 + 平台）──────────────────────────────────────────
say "1/9 构建二进制（CGO_ENABLED=0 —— 本机 macOS SDK 与 CLT linker 不兼容，见 AGENTS.md）"
if [ "$SKIP_BUILD" = "1" ] && [ -x "$SB/bin/bianque-tools" ] && [ -x "$SB/bin/bianque" ]; then
  info "BQ_DIAG_SKIP_BUILD=1：复用沙盘已有二进制"
else
  CGO_ENABLED=0 go build -ldflags "-s -w" -o "$SB/bin/bianque-tools" ./tools/cmd/bianque-tools
  CGO_ENABLED=0 go build -o "$SB/bin/bianque" ./cmd/bianque
  info "构建完成：$SB/bin/bianque-tools, $SB/bin/bianque"
fi
# 平台自检：工具面必须认得 ask-ops
"$SB/bin/bianque-tools" selfcheck ask-ops | head -c 300; echo

# ── 2. 起被诊断主机容器（openssh-server + 真实故障）────────────────────────
say "2/9 起被诊断主机容器（Linux + openssh-server）"
# 先删旧密钥：ssh-keygen 遇到已存在的文件会交互提示（无 TTY 时直接失败）
rm -f "$SB/ssh/id_rsa" "$SB/ssh/id_rsa.pub"
ssh-keygen -t rsa -b 2048 -N '' -C 'bianque-diag-docker@target' -f "$SB/ssh/id_rsa" >/dev/null
chmod 600 "$SB/ssh/id_rsa"
cp "$SB/ssh/id_rsa.pub" "$SB/target/id_rsa.pub"
cp "$ROOT/scripts/diag-docker/target/Dockerfile" "$SB/target/Dockerfile"
docker build -t "$IMAGE" "$SB/target" >"$LOG/docker-build.log" 2>&1 || { tail -20 "$LOG/docker-build.log"; fail "镜像构建失败"; }
docker rm -f "$CONTAINER" >/dev/null 2>&1
# --privileged：容器内要 mount tmpfs 造「磁盘写满」故障；端口映射让宿主机的平台
# 能 SSH 到它（macOS Docker Desktop 上容器 IP 段宿主不可路由，只能走映射端口）。
docker run -d --name "$CONTAINER" --hostname "$CONTAINER" --privileged \
  -p "127.0.0.1:${SSH_PORT}:22" "$IMAGE" >/dev/null
for _ in $(seq 1 20); do nc -z 127.0.0.1 "$SSH_PORT" 2>/dev/null && break; sleep 1; done
nc -z 127.0.0.1 "$SSH_PORT" 2>/dev/null || fail "容器 sshd 未起（见 docker logs ${CONTAINER}）"

say "3/9 注入真实故障（磁盘写满 + 服务反复重启）"
docker exec "$CONTAINER" bash -c '
  set -e
  mkdir -p /data
  mount -t tmpfs -o size=64m tmpfs /data
  dd if=/dev/zero of=/data/backup-archive.bin bs=1M count=200 2>/dev/null || true
  cat >/usr/local/bin/flaky-app.sh <<"EOS"
#!/bin/bash
echo "$(date -Is) [flaky-app] starting, will fail to bind" >> /var/log/flaky-app.log
echo "ERROR $(date -Is) bind: address already in use" >> /var/log/flaky-app.log
exit 1
EOS
  chmod +x /usr/local/bin/flaky-app.sh
  cat >/usr/local/bin/flaky-supervisor.sh <<"EOS"
#!/bin/bash
while true; do /usr/local/bin/flaky-app.sh; sleep 5; done
EOS
  chmod +x /usr/local/bin/flaky-supervisor.sh
  nohup /usr/local/bin/flaky-supervisor.sh >/dev/null 2>&1 &
  sleep 6
' || fail "故障注入失败"
info "容器内现状："
docker exec "$CONTAINER" df -h /data | tail -1 | sed 's/^/     /'
docker exec "$CONTAINER" tail -2 /var/log/flaky-app.log | sed 's/^/     /'

# ── 4. 起平台（mock 模式 + 全隔离）─────────────────────────────────────────
say "4/9 起平台（mock 模式，隔离数据目录与端口）"
export HOME="$SB/home"                      # known_hosts 落沙盘，不污染 ~/.ssh
export BQ_LLM_MOCK=1                        # 不连 LLM，不花额度
export BQ_SERVER_PORT="$PORT"
export BQ_SQLITE_PATH="$SB/data/bianque.db" # 数据目录隔离（连 credentials staging 根也隔离）
export BQ_EXPERTS_DIR="$SB/experts"
export BQ_KNOWLEDGE_DIR="$SB/knowledge"
export BQ_RAG_BACKEND=local                 # 不碰共享 Milvus
export BQ_TOOLS_BIN="$SB/bin/bianque-tools"  # ${BQ_TOOLS_BIN} 不展开 → 整个 MCP server 被剔除
export BQ_CREDENTIAL_KEY="$(openssl rand -hex 32)"
export BQ_APPROVAL_SECRET="$(openssl rand -hex 32)"
nohup "$SB/bin/bianque" -env local >"$LOG/platform.log" 2>&1 &
echo $! >"$LOG/platform.pid"
READY=0
for _ in $(seq 1 60); do
  if [ "$(curl -s -m 3 -o /dev/null -w '%{http_code}' "$BASE/api/v1/sessions" || echo 000)" = "200" ]; then READY=1; break; fi
  sleep 1
done
[ "$READY" = "1" ] || { tail -30 "$LOG/platform.log"; fail "平台未就绪"; }
info "平台就绪：$BASE （日志 $LOG/platform.log）"
info "启动期凭证装配事件：$(grep -o 'env_keys[^]]*]' "$LOG/platform.log" | head -1)"

# ── 5. 建 SSH 凭证（凭证平面 → 注入 BQ_SSH_CONFIG_DIR 给 ask-ops）──────────
say "5/9 建 SSH 凭证（平台凭证平面）"
# 实例名即 ask-ops 主机别名；PEM 换行必须保留（压成一行 → 私钥解析失败）
python3 - "$SB" "$SSH_PORT" "$HOST_ALIAS" >"$OUT/cred-create.json" <<'PY'
import json, sys
sb, port, alias = sys.argv[1], sys.argv[2], sys.argv[3]
priv = open(f"{sb}/ssh/id_rsa").read()
print(json.dumps({
    "name": alias, "type": "ssh",
    "fields": {"address": "127.0.0.1", "port": port, "username": "root", "private_key": priv},
    "labels": ["diag-docker"], "scope": "global",
}))
PY
curl -s -m 30 -X POST -H 'Content-Type: application/json' \
  "$BASE/api/v1/credentials/create" -d @"$OUT/cred-create.json" >"$OUT/cred-create-resp.json"
grep -q '"code":0' "$OUT/cred-create-resp.json" || { cat "$OUT/cred-create-resp.json"; fail "建凭证失败"; }
info "凭证已建并 staging：$(python3 -c "import json;d=json.load(open('$OUT/cred-create-resp.json'))['data'];print(d['name'],d['masked'])")"
info "staging 产物：$(ls "$SB/data/run/credentials/default/ask-ops/ssh_config.d/" 2>/dev/null | tr '\n' ' ')"

# 平台侧读会话/审批需要 admin token（auth 关闭态匿名 viewer 不是 admin）
curl -s -m 15 -X POST -H 'Content-Type: application/json' \
  "$BASE/api/v1/auth/login" -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\"}" >"$OUT/login.json"
TOKEN="$(python3 -c "import json;print(json.load(open('$OUT/login.json'))['data']['token'])" 2>/dev/null || true)"
[ -n "$TOKEN" ] || fail "admin 登录失败（检查 BQ_DIAG_ADMIN_PASSWORD）"

# ── 5.5 凭证「测试」按钮：真认证探活（坏私钥必须被拒）──────────────────────
say "5.5/9 凭证测试：真认证探活（坏私钥必须报失败）"
# 造一把**格式合法但容器不信任**的私钥：PEM 解析得过（不是格式错），公钥不在
# 容器 authorized_keys → SSH 认证必然失败。这正是旧实现（probe_host 只做 TCP
# 探活）会误报 ok 的场景——TCP 通就判「凭证可用」，运维据此以为机器能采集。
rm -f "$SB/ssh/bad_id_rsa" "$SB/ssh/bad_id_rsa.pub"
ssh-keygen -t rsa -b 2048 -N '' -C 'bianque-diag-docker@not-trusted' -f "$SB/ssh/bad_id_rsa" >/dev/null
chmod 600 "$SB/ssh/bad_id_rsa"
python3 - "$SB" "$SSH_PORT" >"$OUT/cred-bad.json" <<'PY'
import json, sys
sb, port = sys.argv[1], sys.argv[2]
priv = open(f"{sb}/ssh/bad_id_rsa").read()
print(json.dumps({
    "name": "diagbadkey", "type": "ssh",
    "fields": {"address": "127.0.0.1", "port": port, "username": "root", "private_key": priv},
    "labels": ["diag-docker"], "scope": "global",
}))
PY
curl -s -m 30 -X POST -H 'Content-Type: application/json' \
  "$BASE/api/v1/credentials/create" -d @"$OUT/cred-bad.json" >"$OUT/cred-bad-resp.json"
grep -q '"code":0' "$OUT/cred-bad-resp.json" || { cat "$OUT/cred-bad-resp.json"; fail "建坏私钥凭证失败"; }
cred_test() { # cred_test <name> → $OUT/cred-test-<name>.json
  curl -s -m 60 -X POST -H 'Content-Type: application/json' -H "Authorization: Bearer $TOKEN" \
    "$BASE/api/v1/credentials/test" -d "{\"name\":\"$1\"}" >"$OUT/cred-test-$1.json"
}
cred_test "$HOST_ALIAS"
cred_test "diagbadkey"
for n in "$HOST_ALIAS" diagbadkey; do
  info "凭证测试 ${n}：$(python3 -c "
import json
d=json.load(open('$OUT/cred-test-${n}.json'))['data']
print('ok=%s reason=%s' % (d.get('ok'), (d.get('reason') or '')[:120]))
" 2>/dev/null || echo '解析失败')"
done

# ── 6. 建诊断链（只读采集 + 人工闸门）──────────────────────────────────────
say "6/9 建诊断链（tool 节点只读采集 + approval 闸门）"
cat >"$OUT/chain.yaml" <<'YAML'
slug: workflow/custom/diag-docker
name: 容器主机诊断实测链
description: 实测链：只读采集真实 Linux 容器主机证据 + 人工闸门
steps:
  - type: tool
    tool: ask-ops.get_hardware_inventory
    args:
      host: "{{host}}"
      section: "disk"
  - type: tool
    tool: ask-ops.get_dir_usage
    args:
      host: "{{host}}"
      path: "/"
  - type: tool
    tool: ask-ops.get_performance_snapshot
    args:
      host: "{{host}}"
      section: "all"
  - type: tool
    tool: ask-ops.get_logs
    args:
      host: "{{host}}"
      level: "err"
      since: "1 hour ago"
  - type: approval
    prompt: "确认对 {{host}} 执行磁盘清理处置（删除 /data 下归档文件）？"
YAML
python3 - "$SB" >"$OUT/chain-create.json" <<'PY'
import json, sys
sb = sys.argv[1]
spec = open(f"{sb}/out/chain.yaml").read()
print(json.dumps({
    "slug": "workflow/custom/diag-docker", "name": "容器主机诊断实测链",
    "description": "实测链：只读采集真实 Linux 容器主机证据 + 人工闸门", "spec_yaml": spec,
}))
PY
curl -s -m 30 -X POST -H 'Content-Type: application/json' \
  "$BASE/api/v1/chains/create" -d @"$OUT/chain-create.json" >"$OUT/chain-create-resp.json"
grep -q '"code":0' "$OUT/chain-create-resp.json" || { cat "$OUT/chain-create-resp.json"; fail "建链失败"; }
CHAIN_ID="$(python3 -c "import json;print(json.load(open('$OUT/chain-create-resp.json'))['data']['chain']['id'])")"
info "链已建：${CHAIN_ID}（创建态为停用，需显式启用）"
curl -s -m 30 -X POST -H 'Content-Type: application/json' \
  "$BASE/api/v1/chains/enabled" -d "{\"chain_id\":\"$CHAIN_ID\",\"enabled\":true}" >"$OUT/chain-enable.json"
grep -q '"code":0' "$OUT/chain-enable.json" || { cat "$OUT/chain-enable.json"; fail "启用链失败"; }
info "链已启用"

# ── 7. 触发诊断 → 等审批闸门 → 批准 ────────────────────────────────────────
say "7/9 触发诊断（工单：磁盘占用高 + 服务反复重启）"
curl -s -m 60 -X POST -H 'Content-Type: application/json' \
  "$BASE/api/v1/chains/run" \
  -d "{\"chain_id\":\"$CHAIN_ID\",\"input\":\"主机磁盘占用高且某服务反复重启，请诊断并给出处置方案\",\"host\":\"$HOST_ALIAS\"}" \
  >"$OUT/chain-run.json"
SID="$(python3 -c "import json;print(json.load(open('$OUT/chain-run.json'))['data']['session_id'])")"
info "会话已建：$SID"

AID=""
for _ in $(seq 1 60); do
  sleep 2
  AID="$(curl -s -m 10 -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/approvals" \
    | python3 -c "
import json,sys
d=json.load(sys.stdin)['data']['items']
m=[a for a in d if a.get('status')=='pending' and a.get('session_id')=='$SID']
print(m[0]['approval_id'] if m else '')
" 2>/dev/null || echo "")"
  [ -n "$AID" ] && break
done
[ -n "$AID" ] || fail "没等到审批闸门（查 $LOG/platform.log）"
info "审批闸门已触发：$AID"
curl -s -m 10 -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/approvals/$AID" >"$OUT/approval.json"
info "审批单：$(python3 -c "
import json;d=json.load(open('$OUT/approval.json'))['data'];a=d.get('approval',d)
print('status=%s request_type=%s risk=%s' % (a.get('status'),a.get('request_type'),a.get('risk_level')))
")"

curl -s -m 30 -X POST -H 'Content-Type: application/json' -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/v1/approvals/$AID/decide" -d '{"decision":"approved"}' >"$OUT/approval-decide.json"
grep -q '"status":"approved"' "$OUT/approval-decide.json" || { cat "$OUT/approval-decide.json"; fail "审批失败"; }
info "已批准"

STATUS=""
for _ in $(seq 1 40); do
  sleep 2
  STATUS="$(sqlite3 "$SB/data/bianque.db" "SELECT status FROM bq_session WHERE session_id='$SID';" 2>/dev/null || echo "")"
  case "$STATUS" in succeeded|failed|done|completed) break;; esac
done
info "会话终态：$STATUS"

# ── 8. 取证 ────────────────────────────────────────────────────────────────
say "8/9 取证（环节报告 / 案例报告 / 原始工具输出）"
sqlite3 -separator ' | ' "$SB/data/bianque.db" \
  "SELECT seq,step_type,status,agent_slug,substr(coalesce(report_json,''),1,800) FROM bq_case_step WHERE session_id='$SID' ORDER BY seq;" \
  >"$OUT/steps.txt"
sqlite3 -separator ' | ' "$SB/data/bianque.db" \
  "SELECT (SELECT created_at FROM bq_session WHERE session_id='$SID'),(SELECT created_at FROM bq_approval WHERE session_id='$SID'),(SELECT decided_at FROM bq_approval WHERE session_id='$SID'),(SELECT updated_at FROM bq_session WHERE session_id='$SID');" \
  >"$OUT/timeline.txt"
# 治理证据：审批单行 + 每次工具调用的审计裁决
sqlite3 -separator ' | ' "$SB/data/bianque.db" \
  "SELECT approval_id,status,request_type,risk_level,created_at,decided_at,decided_by FROM bq_approval WHERE session_id='$SID';" \
  >"$OUT/approval-row.txt"
sqlite3 -separator ' | ' "$SB/data/bianque.db" \
  "SELECT type,substr(payload,1,300) FROM bq_event WHERE session_id='$SID' AND type IN ('operation_audited','approval_requested','approval_decided','chain_gate_requested') ORDER BY id;" \
  >"$OUT/audit.txt"
# 采集原文产物（证据层）：链 tool 节点把**完整原文**落 bq_artifact/bq_artifact_version
# （此前只以 400/600 截断形态进报告，截断点还常切在 JSON 中间；bq_artifact 0 行）。
sqlite3 -separator ' | ' "$SB/data/bianque.db" \
  "SELECT a.kind, a.title, v.size, substr(replace(v.content,char(10),' '),1,80) FROM bq_artifact a JOIN bq_artifact_version v ON v.artifact_id=a.artifact_id ORDER BY a.id;" \
  >"$OUT/artifacts.txt"
CASE_ID="$(sqlite3 "$SB/data/bianque.db" "SELECT case_id FROM bq_session WHERE session_id='$SID';")"
curl -s -m 30 -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/cases/$CASE_ID/report" >"$OUT/report.md"
# 原始工具输出直取（不受报告 400 字符截断影响）
for tool in get_hardware_inventory get_dir_usage get_performance_snapshot get_logs; do
  case "$tool" in
    get_hardware_inventory) args='{"host":"'"$HOST_ALIAS"'","section":"disk"}' ;;
    get_dir_usage)          args='{"host":"'"$HOST_ALIAS"'","path":"/"}' ;;
    get_performance_snapshot) args='{"host":"'"$HOST_ALIAS"'","section":"all"}' ;;
    get_logs)               args='{"host":"'"$HOST_ALIAS"'","level":"err","since":"1 hour ago"}' ;;
  esac
  curl -s -m 60 -X POST -H 'Content-Type: application/json' -H "Authorization: Bearer $TOKEN" \
    "$BASE/api/v1/chains/node-probe" \
    -d "{\"tool\":\"ask-ops.$tool\",\"args_json\":\"$(printf '%s' "$args" | sed 's/"/\\"/g')\",\"host\":\"$HOST_ALIAS\"}" \
    >"$OUT/raw-$tool.json"
done
info "证据落盘：$OUT"

# ── 9. 自检（证据必须是「真的」）───────────────────────────────────────────
say "9/9 自检"
RC=0
check() { # check <描述> <文件> <必须出现的串>
  if grep -qF "$3" "$2" 2>/dev/null; then
    info "PASS  $1"
  else
    info "FAIL  $1（$2 里找不到「$3」）"; RC=1
  fi
}
check "SSH 采集到容器真实磁盘占用（/data 100%）" "$OUT/raw-get_hardware_inventory.json" "100% /data"
check "SSH 采集到容器真实目录体积排行"          "$OUT/raw-get_dir_usage.json"        "dir_usage"
# du -x 不跨文件系统 → 独立挂载的 /data 不进目录排行；mounts_high_usage 维度
# 补上这个盲区（否则「/data 100% 却查无此目录」像采集漏报）。
check "目录体积排行带挂载点高使用率维度"        "$OUT/raw-get_dir_usage.json"        "mounts_high_usage"
check "挂载点维度实测到 /data"                   "$OUT/raw-get_dir_usage.json"        "/data"
# 容器与宿主共享内核 → dmesg 含兄弟容器日志（跨租户泄漏面）→ 容器语境必须跳过。
check "容器目标跳过 dmesg（跨租户泄漏面）"      "$OUT/raw-get_logs.json"             "skipped:"
check "采集到容器内反复重启服务的日志"          "$OUT/raw-get_logs.json"             "flaky-app.log"
check "案例报告含容器内证据"                    "$OUT/report.md"                     "ask-ops.get_hardware_inventory"
check "审批闸门被触发并批准"                    "$OUT/steps.txt"                    "approval | approved"
check "每次采集都过了审计闸门"                  "$OUT/audit.txt"                    "readonly_allowlist"
check "审批单已落库"                            "$OUT/approval-row.txt"             "chain_gate"
# 连接池生效值必须被打印且有界：缺省 MaxOpenConns=0（不限）会打满 PG
# max_connections → 全站 too many clients（生产就绪阻塞项 Top10 #2）。
if grep -q "数据库连接池：max_open=[1-9]" "$LOG/platform.log"; then
  info "PASS  连接池有界且生效值已留痕（$(grep -o '数据库连接池：max_open=[0-9]* max_idle=[0-9]*' "$LOG/platform.log" | head -1)）"
else
  info "FAIL  连接池生效值未见（max_open=0=不限，或未打印）——查 $LOG/platform.log"; RC=1
fi
# 授权档位必须留痕（商业化前置 §2.7）：沙盘未装 license → community edition
# 且**带原因**（不静默）。静默会让「买了 license 却没生效」无从察觉。
if grep -q "授权档位：community edition（" "$LOG/platform.log"; then
  info "PASS  授权档位已留痕（未装 license → community edition，且带原因）"
else
  info "FAIL  启动日志未见授权档位留痕——查 $LOG/platform.log"; RC=1
fi
# 采集原文落产物：完整原文进 bq_artifact（证据层），报告体仍截断（渲染层）。
check "采集原文已落产物（bq_artifact 非空）"    "$OUT/artifacts.txt"                 "链采集原文"
if awk -F' \\| ' '{if ($3+0 > 400) ok=1} END{exit !ok}' "$OUT/artifacts.txt" 2>/dev/null; then
  info "PASS  产物内容超 400 字符（完整原文，非渲染层截断）"
else
  info "FAIL  产物内容未超 400 字符（存的是截断版）"; RC=1
fi
# 凭证测试真认证：好私钥必须通过；坏私钥必须被拒（旧实现只做 TCP 探活 → 假绿）。
if python3 -c "
import json,sys
sys.exit(0 if json.load(open('$OUT/cred-test-$HOST_ALIAS.json'))['data'].get('ok') else 1)
" 2>/dev/null; then
  info "PASS  凭证测试：好私钥真认证通过"
else
  info "FAIL  凭证测试：好私钥真认证未通过（$OUT/cred-test-$HOST_ALIAS.json）"; RC=1
fi
if python3 -c "
import json,sys
d=json.load(open('$OUT/cred-test-diagbadkey.json'))['data']
sys.exit(0 if (not d.get('ok')) and ('认证失败' in (d.get('reason') or '') or 'authenticate' in (d.get('reason') or '')) else 1)
" 2>/dev/null; then
  info "PASS  凭证测试：坏私钥被拒（旧实现会误报 ok）"
else
  info "FAIL  凭证测试：坏私钥未被拒＝假绿（$OUT/cred-test-diagbadkey.json）"; RC=1
fi
if [ "$STATUS" != "succeeded" ]; then info "FAIL  会话终态=${STATUS}（期望 succeeded）"; RC=1; fi
# 设计说明（非缺陷）：approval 节点是闸门不是报告节点，其问语按设计不进结论聚合，
# 所以案例报告里查不到闸门文案——闸门证据在 bq_approval 与 approval_decided 事件里。
info "NOTE 案例报告不含闸门问语（approval 是闸门不是报告节点，按设计不进结论聚合）"
# 已知缺陷留痕：性能快照的 ps 命令会看到批处理脚本自身命令行 → 定界符自撞 → 整份快照丢弃
if grep -q "delimiter collision" "$OUT/raw-get_performance_snapshot.json"; then
  info "KNOWN 性能快照命中批处理定界符自撞（见报告「易用性缺口」#1）"
fi

if [ "$RC" = "0" ]; then
  say "实测全链路跑通 ✅  证据目录：$OUT"
else
  say "自检未全绿（见上）"
fi
exit $RC
