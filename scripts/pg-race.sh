#!/usr/bin/env bash
# pg-race.sh — 在一次性 PG 实例上跑多副本竞态判据（M6，spec §10「standalone+容器 PG」）。
#
# 用法：
#   scripts/pg-race.sh                 # 一次性 PG（docker 优先；镜像拉不到/无 docker 时回退本机 initdb）
#   BQ_PG_DSN=... scripts/pg-race.sh   # 用外部 PG（CI service / 现成实例），不起实例
#   POSTGRES_IMAGE=... scripts/pg-race.sh  # 覆盖容器镜像（内网/离线源）
#   PG_RACE_MODE=local scripts/pg-race.sh  # 跳过 docker 直接本机 initdb（拉取被墙时省等待）
#
# 判据（跑什么、为什么）：internal/service/automation/automation_pg_test.go —
# 两个 AutomationSvc 副本独立连接池、barrier 同时 HandleFire 同一拍：
# 恰一方建会话（防双发）、run 行唯一、trace 三面同值。
# 既有 cluster(Redis)+SQLite 用例把并发唯一键时序抹平了；PG 才会真实阻塞第二个
# INSERT 到 winner 提交后报 23505，走生产同款「插入失败→复查→落败方分流」路径。
#
# 三条来源的优先级：显式 DSN > docker 一次性容器 > 本机 initdb 临时集群
# （PG 语义等价；容器拉取被墙的环境仍可验，判据不降级）。
#
# 退出码：用例失败/实例起不来 ⇒ 非 0（不静默跳过）。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

log() { printf '%s\n' "── $*"; }
die() { printf '%s\n' "✗ $*" >&2; exit 1; }

RUN_ARGS=(-race ./internal/service/automation/ -run 'TestPGMultiReplica' -count=1 -v)

if [ -n "${BQ_PG_DSN:-}" ]; then
  log "使用外部 PG（BQ_PG_DSN 已设置）"
  BQ_PG_DSN="${BQ_PG_DSN}" go test "${RUN_ARGS[@]}"
  exit $?
fi

CONTAINER=""
PGDATA=""
LOCAL_STARTED=0
cleanup() {
  if [ "${LOCAL_STARTED}" = "1" ] && [ -n "${PGDATA}" ]; then
    pg_ctl -D "${PGDATA}" stop -m immediate >/dev/null 2>&1 || true
    rm -rf "$(dirname "${PGDATA}")"
  fi
  if [ -n "${CONTAINER}" ]; then
    docker rm -f "${CONTAINER}" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

# ── 形态一：docker 一次性容器（本地有镜像或能拉到时）──
try_docker() {
  command -v docker >/dev/null 2>&1 || return 2
  docker info >/dev/null 2>&1 || return 2

  local image="${POSTGRES_IMAGE:-postgres:16-alpine}"
  if ! docker image inspect "${image}" >/dev/null 2>&1; then
    local pulled=0
    local cand seen=" "
    for cand in "${image}" "postgres:16-alpine" "docker.m.daocloud.io/library/postgres:16-alpine"; do
      case "${seen}" in *" ${cand} "*) continue ;; esac
      seen="${seen}${cand} "
      log "拉取镜像 ${cand}"
      if docker pull "${cand}" >/dev/null 2>&1; then
        image="${cand}"
        pulled=1
        break
      fi
    done
    [ "${pulled}" = "1" ] || return 2
  fi

  log "启动一次性 PG 容器（${image}）"
  CONTAINER="bq-pg-race-$$"
  docker run -d --name "${CONTAINER}" \
    -e POSTGRES_USER=bianque -e POSTGRES_PASSWORD=bianque -e POSTGRES_DB=bianque \
    -p 127.0.0.1::5432 "${image}" >/dev/null || { CONTAINER=""; return 2; }
  local port
  port="$(docker port "${CONTAINER}" 5432/tcp | awk -F: '{print $NF}' | head -1)"
  [ -n "${port}" ] || return 2

  log "等待 PG 就绪（127.0.0.1:${port}）"
  local i
  for i in $(seq 1 60); do
    if docker exec "${CONTAINER}" pg_isready -U bianque -d bianque >/dev/null 2>&1; then
      break
    fi
    sleep 1
  done
  docker exec "${CONTAINER}" pg_isready -U bianque -d bianque >/dev/null 2>&1 || return 2

  log "跑 PG 多副本竞态（go test -race；容器 ${image}）"
  local rc=0
  BQ_PG_DSN="host=127.0.0.1 port=${port} user=bianque password=bianque dbname=bianque sslmode=disable" \
    go test "${RUN_ARGS[@]}" || rc=$?
  return "${rc}"
}

# ── 形态二：本机 initdb 临时集群（容器拉取被墙/无 docker 时的等价面）──
run_local_pg() {
  command -v initdb >/dev/null 2>&1 && command -v pg_ctl >/dev/null 2>&1 \
    && command -v createdb >/dev/null 2>&1 && command -v psql >/dev/null 2>&1 \
    || die "docker 不可用且本机无 initdb/pg_ctl/createdb/psql——请设置 BQ_PG_DSN 指向现成 PG"
  local base port
  base="$(mktemp -d "${TMPDIR:-/tmp}/bq-pg-race.XXXXXX")"
  PGDATA="${base}/data"
  log "本机 initdb 临时集群（${PGDATA}）"
  initdb -D "${PGDATA}" -U bianque --auth=trust >/dev/null 2>&1 || die "initdb 失败"
  port=$(( (RANDOM % 10000) + 40000 ))
  pg_ctl -D "${PGDATA}" -o "-p ${port} -h 127.0.0.1" -l "${base}/server.log" start >/dev/null 2>&1 \
    || die "pg_ctl start 失败（见 ${base}/server.log）"
  LOCAL_STARTED=1
  local i
  for i in $(seq 1 30); do
    if psql -h 127.0.0.1 -p "${port}" -U bianque -d postgres -c 'select 1' >/dev/null 2>&1; then
      break
    fi
    sleep 0.5
  done
  createdb -h 127.0.0.1 -p "${port}" -U bianque bianque || die "createdb 失败"

  log "跑 PG 多副本竞态（go test -race；本机 PG ${port}）"
  BQ_PG_DSN="host=127.0.0.1 port=${port} user=bianque dbname=bianque sslmode=disable" \
    go test "${RUN_ARGS[@]}"
}

MODE="${PG_RACE_MODE:-auto}"
rc=2
if [ "${MODE}" != "local" ]; then
  try_docker || rc=$?
fi
if [ "${rc}" = "0" ]; then
  exit 0
fi
if [ "${rc}" != "2" ]; then
  exit "${rc}"   # 用例失败（0/1 区间）——不得回退重跑掩盖红
fi
log "docker 形态不可用（无 daemon / 镜像拉不到）→ 回退本机 initdb"
run_local_pg