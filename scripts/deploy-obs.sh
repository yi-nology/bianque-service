#!/usr/bin/env bash
# deploy-obs.sh — 观测面（Langfuse + OTel Collector + Jaeger，可选 Prometheus/Grafana）
# 一键起栈与验收（批次五百九十三）。
#
# 用法：
#   scripts/deploy-obs.sh --dir /opt/bianque            # 起观测面（Langfuse+collector+Jaeger）
#   scripts/deploy-obs.sh --dir /opt/bianque --metrics  # 追加 Prometheus+Grafana
#   scripts/deploy-obs.sh --dir /opt/bianque --check    # 只验收（不起栈、不改 .env）
#   scripts/deploy-obs.sh --dir ./deploy/compose        # 本机（与主 compose 同目录）
#
# 幂等：缺失的密钥才生成（已有值不覆盖——轮换 NEXTAUTH_SECRET 会让已登录会话失效，
# 轮换 ENCRYPTION_KEY 会让已存 Langfuse 凭据失效，都不该被「重跑一次」意外触发）。
#
# 前置：
#   - 部署目录里已有 docker-compose.yml + obs/（本仓 deploy/compose 的拷贝）；
#   - .env 已存在（cp .env.example .env）；
#   - 主 compose 的 postgres 已起（本脚本只建库，不负责起业务栈）。
#
# 退出码：0=全部验收通过；非零=任一项失败（打印定位命令）。
set -euo pipefail

DIR="${BQ_DEPLOY_DIR:-/opt/bianque}"
WITH_METRICS=0
CHECK_ONLY=0

while [ $# -gt 0 ]; do
  case "$1" in
    --dir) DIR="$2"; shift 2 ;;
    --metrics) WITH_METRICS=1; shift ;;
    --check) CHECK_ONLY=1; shift ;;
    -h|--help) sed -n '2,22p' "$0"; exit 0 ;;
    *) echo "未知参数: $1（--help 看用法）" >&2; exit 2 ;;
  esac
done

DIR="$(cd "$DIR" && pwd)"
ENV_FILE="$DIR/.env"
BASE_COMPOSE="$DIR/docker-compose.yml"
OBS_COMPOSE="$DIR/obs/docker-compose.obs.yml"
METRICS_COMPOSE="$DIR/obs/docker-compose.metrics.yml"

die() { echo "FATAL: $*" >&2; exit 1; }
say() { echo "== $*"; }

[ -f "$BASE_COMPOSE" ] || die "缺 ${BASE_COMPOSE}（部署目录不对？用 --dir 指定）"
[ -f "$OBS_COMPOSE" ] || die "缺 ${OBS_COMPOSE}（从本仓 deploy/compose/obs 同步过来）"
[ -f "$ENV_FILE" ] || die "缺 ${ENV_FILE}（先 cp .env.example .env 并填写基础项）"
command -v docker >/dev/null || die "docker 不存在"
docker compose version >/dev/null 2>&1 || die "需要 docker compose v2（docker compose version 失败）"

FILES=(-f "$BASE_COMPOSE" -f "$OBS_COMPOSE")
if [ "$WITH_METRICS" = "1" ]; then
  [ -f "$METRICS_COMPOSE" ] || die "缺 ${METRICS_COMPOSE}（从本仓 deploy/compose/obs 同步过来）"
  FILES+=(-f "$METRICS_COMPOSE")
fi
# --project-directory 让 overlay 里的 ./obs/... 相对路径恒解析到部署根（与从哪个
# 目录调用无关）；--env-file 显式指定，避免 docker compose 去调用者 cwd 找 .env。
COMPOSE=(docker compose --project-directory "$DIR" --env-file "$ENV_FILE" "${FILES[@]}")

env_get() { # key default
  local v
  v="$(grep -E "^$1=" "$ENV_FILE" | tail -1 | cut -d= -f2- || true)"
  if [ -z "${v}" ]; then echo "$2"; else echo "$v"; fi
}

# ── 1. 密钥（幂等）────────────────────────────────────────────────────────────
ensure_secrets() {
  say "补全 .env 观测面密钥（缺才生成）"
  python3 - "$ENV_FILE" <<'PY'
import base64, re, secrets, sys, urllib.parse

path = sys.argv[1]
text = open(path, encoding="utf-8").read()
lines = text.split("\n")

vals, order = {}, []
for l in lines:
    m = re.match(r'^([A-Z0-9_]+)=(.*)$', l)
    if m:
        vals[m.group(1)] = m.group(2)
        order.append(m.group(1))

def ensure(k, genfn=None, suffix=""):
    if vals.get(k):
        return False
    vals[k] = (genfn() if genfn else secrets.token_hex(32)) + suffix
    if k not in order:
        order.append(k)
    return True

changed = []
for k in ("LANGFUSE_NEXTAUTH_SECRET", "LANGFUSE_SALT", "LANGFUSE_ENCRYPTION_KEY",
          "LANGFUSE_CLICKHOUSE_PASSWORD", "LANGFUSE_REDIS_AUTH",
          "LANGFUSE_S3_ACCESS_KEY_ID", "LANGFUSE_S3_SECRET_ACCESS_KEY",
          "LANGFUSE_INIT_USER_PASSWORD"):
    if ensure(k):
        changed.append(k)
# 项目 API 键对：Langfuse init 只要求非空任意串，但用官方前缀便于人眼辨认。
if ensure("LANGFUSE_PK", lambda: "lf-pk-" + secrets.token_hex(16)):
    changed.append("LANGFUSE_PK")
if ensure("LANGFUSE_SK", lambda: "lf-sk-" + secrets.token_hex(16)):
    changed.append("LANGFUSE_SK")
if ensure("LANGFUSE_INIT_USER_EMAIL", lambda: "admin@bianque.local"):
    changed.append("LANGFUSE_INIT_USER_EMAIL")
if not vals.get("LANGFUSE_INIT_USER_NAME"):
    vals["LANGFUSE_INIT_USER_NAME"] = "admin"
    changed.append("LANGFUSE_INIT_USER_NAME")

# 派生值：auth_b64 与 database_url 必须与 pk/sk、PG 口令保持一致——每次重算
# （派生值不是「用户配置」，覆盖它不违反幂等纪律）。
b64 = base64.b64encode(f'{vals["LANGFUSE_PK"]}:{vals["LANGFUSE_SK"]}'.encode()).decode()
if vals.get("LANGFUSE_AUTH_B64") != b64:
    vals["LANGFUSE_AUTH_B64"] = b64
    changed.append("LANGFUSE_AUTH_B64")

pw = vals.get("POSTGRES_PASSWORD") or "bianque"
dsn = "postgresql://bianque:%s@postgres:5432/langfuse" % urllib.parse.quote(pw, safe="")
if vals.get("LANGFUSE_DATABASE_URL") != dsn:
    vals["LANGFUSE_DATABASE_URL"] = dsn
    changed.append("LANGFUSE_DATABASE_URL")

if not vals.get("LANGFUSE_PUBLIC_URL"):
    port = vals.get("LANGFUSE_PORT") or "3210"
    vals["LANGFUSE_PUBLIC_URL"] = "http://localhost:" + port
    changed.append("LANGFUSE_PUBLIC_URL")
if not vals.get("GRAFANA_ADMIN_PASSWORD"):
    vals["GRAFANA_ADMIN_PASSWORD"] = secrets.token_hex(16)
    changed.append("GRAFANA_ADMIN_PASSWORD")

# 重写：保留注释与其他行，只替换已知键的值（位置不变），新键追加到尾部。
out, written = [], set()
for l in lines:
    m = re.match(r'^([A-Z0-9_]+)=(.*)$', l)
    if m and m.group(1) in vals:
        out.append(f"{m.group(1)}={vals[m.group(1)]}")
        written.add(m.group(1))
    else:
        out.append(l)
for k in order:
    if k not in written:
        out.append(f"{k}={vals[k]}")
    written.add(k)
open(path, "w", encoding="utf-8").write("\n".join(out))
print("生成/更新: " + (", ".join(changed) if changed else "无（全部已存在）"))
PY
  chmod 600 "$ENV_FILE"
}

# ── 2. Langfuse 库（幂等）─────────────────────────────────────────────────────
ensure_langfuse_db() {
  say "确保 postgres 存在 langfuse 库"
  if ! "${COMPOSE[@]}" ps --status running --services postgres 2>/dev/null | grep -qx postgres; then
    die "postgres 未运行：先起业务栈（docker compose -f docker-compose.yml up -d postgres）"
  fi
  local exists
  exists="$("${COMPOSE[@]}" exec -T postgres psql -U bianque -d bianque -tAc \
    "SELECT 1 FROM pg_database WHERE datname='langfuse'" | tr -d '[:space:]' || true)"
  if [ "$exists" = "1" ]; then
    say "langfuse 库已存在（跳过）"
  else
    "${COMPOSE[@]}" exec -T postgres psql -U bianque -d bianque -c "CREATE DATABASE langfuse" >/dev/null
    say "已创建 langfuse 库"
  fi
}

# ── 3. 指标面令牌文件（幂等）──────────────────────────────────────────────────
ensure_metrics_token() {
  local dir="$DIR/obs/secrets"
  mkdir -p "$dir"
  # 空文件=匿名模式（服务端未设 security.metrics_token 时忽略 Authorization 头）
  printf '%s' "$(env_get METRICS_TOKEN '')" > "$dir/metrics_token"
  chmod 600 "$dir/metrics_token"
  say "指标令牌文件已就绪: obs/secrets/metrics_token（$( [ -s "$dir/metrics_token" ] && echo '带 Bearer' || echo '空=匿名' )）"
}

# ── 4. 起栈 ───────────────────────────────────────────────────────────────────
start_stack() {
  if [ "$WITH_METRICS" = "1" ]; then
    ensure_metrics_token
  fi
  say "拉起观测面（首次启动 ClickHouse 迁移需 1–3 分钟）"
  "${COMPOSE[@]}" up -d langfuse-clickhouse langfuse-redis langfuse-minio langfuse-web langfuse-worker otel-collector jaeger
  if [ "$WITH_METRICS" = "1" ]; then
    "${COMPOSE[@]}" up -d prometheus grafana
  fi
}

# ── 5. 验收 ───────────────────────────────────────────────────────────────────
wait_http() { # url timeout_secs desc
  local url="$1" budget="$2" desc="$3" i=0
  while [ "$i" -lt "$budget" ]; do
    if curl -fsS -m 3 "$url" >/dev/null 2>&1; then
      say "OK   $desc"
      return 0
    fi
    i=$((i + 2))
    sleep 2
  done
  echo "FAIL ${desc}（$url 在 ${budget}s 内未就绪）" >&2
  return 1
}

verify() {
  local fail=0
  local lf_port jaeger_port prom_port grafana_port
  lf_port="$(env_get LANGFUSE_PORT 3210)"
  jaeger_port=16686
  prom_port="$(env_get PROMETHEUS_PORT 9090)"
  grafana_port="$(env_get GRAFANA_PORT 3000)"

  say "验收：Langfuse/Jaeger/collector"
  wait_http "http://127.0.0.1:${lf_port}/api/public/health" 300 "Langfuse health" || fail=1
  wait_http "http://127.0.0.1:${jaeger_port}/api/services" 60 "Jaeger API" || fail=1
  if "${COMPOSE[@]}" ps --status running --services otel-collector 2>/dev/null | grep -qx otel-collector; then
    say "OK   otel-collector 容器运行中"
  else
    echo "FAIL otel-collector 未运行" >&2; fail=1
  fi

  if [ "$WITH_METRICS" = "1" ]; then
    say "验收：Prometheus/Grafana"
    wait_http "http://127.0.0.1:${prom_port}/-/ready" 120 "Prometheus ready" || fail=1
    wait_http "http://127.0.0.1:${grafana_port}/api/health" 120 "Grafana health" || fail=1
  fi

  if [ "$fail" = "0" ]; then
    echo
    say "观测面就绪"
    echo "   Langfuse UI : http://<host>:${lf_port}（账号见 .env LANGFUSE_INIT_USER_EMAIL / LANGFUSE_INIT_USER_PASSWORD）"
    echo "   Jaeger UI   : ssh -L ${jaeger_port}:127.0.0.1:${jaeger_port} <host> 后 http://127.0.0.1:${jaeger_port}"
    echo "   OTLP 入口   : 127.0.0.1:4317（bianque 容器内走 otel-collector:4317）"
    if [ "$WITH_METRICS" = "1" ]; then
      echo "   Grafana     : http://127.0.0.1:${grafana_port}（admin / .env GRAFANA_ADMIN_PASSWORD；看板 bianque/可观测总览）"
    fi
    echo
    echo "   应用侧接线：etc/config-<env>.yaml"
    echo "     otel: { enable: true, endpoint: otel-collector:4317, insecure: true, sample_ratio: 1.0 }"
    echo "     otel.capture_content: true   # 想看到 prompt/completion 正文时才开（缺省关；开启=正文进 trace store，已脱敏）"
    echo "   然后重启 bianque 进程生效（排水窗内重启）。"
  else
    echo >&2
    echo "定位命令：" >&2
    echo "   ${COMPOSE[*]} logs --tail=120 langfuse-web" >&2
    echo "   ${COMPOSE[*]} logs --tail=120 otel-collector" >&2
    echo "   ${COMPOSE[*]} ps" >&2
    return 1
  fi
}

if [ "$CHECK_ONLY" = "1" ]; then
  verify
  exit $?
fi

ensure_secrets
ensure_langfuse_db
start_stack
verify