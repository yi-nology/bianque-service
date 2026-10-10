#!/usr/bin/env bash
# deploy-215.sh — 215 生产部署一条命令（两种模式，回滚点自动留）。
#
# 用法：
#   scripts/deploy-215.sh                  # 默认 rsync 模式（现役形态）：交叉编译 → 备份 →
#                                          #   rsync 二进制 → compose build → up -d
#   scripts/deploy-215.sh --image          # 镜像模式：本地 buildx 构建带 commit tag 的镜像 →
#                                          #   docker save|load 传 215 → retag bianque:local → up -d
#   scripts/deploy-215.sh --experts        # 任意模式追加 experts 同步（仅 seed 变更后用；先备份 --delete）
#
# 机制说明：215 compose 把 experts 挂 ro、镜像内 COPY 二进制——experts 只能宿主机侧
# rsync 维护；镜像模式=本地 buildx 用同一 Dockerfile 构建（构建位从服务器移到本地），
# load 后 retag 成 compose 引用的 bianque:local，**compose 零改动**。回滚=load 旧 tag
# 镜像（.bak 期二进制仍可 cp 回退 rsync 模式）。etc/knowledge 永不同步。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REMOTE="${BQ_DEPLOY_REMOTE:-root@10.44.129.215}"   # 直连（235 跳板 22 口不通，绕开 ProxyJump）
DIR="${BQ_DEPLOY_DIR:-/opt/bianque}"
SSH="ssh -o ProxyJump=none -o ConnectTimeout=15 ${REMOTE}"
# RSYNC_RSH 环境变量携带 ssh 参数（-e 拼多参数会被 rsync 当源路径，实弹在案）
export RSYNC_RSH="ssh -o ProxyJump=none"

MODE="rsync"; SYNC_EXPERTS=0
for a in "$@"; do
  case "$a" in
    --image) MODE="image" ;;
    --experts) SYNC_EXPERTS=1 ;;
    *) echo "未知参数: ${a}（支持 --image / --experts）"; exit 1 ;;
  esac
done

cd "${ROOT}"
VER="$(git rev-parse --short HEAD)"
echo "── 部署版本 ${VER}（模式: ${MODE}）"

# ── 本地构建 ──
echo "── 交叉编译（内嵌控制台 + tools）"
make release-standalone >/dev/null
[ -x tools/dist/bianque-tools-linux-amd64 ] || make -C tools cross >/dev/null

if [ "${MODE}" = "image" ]; then
  echo "── 本地 buildx 镜像构建（复用 Dockerfile，tag: bianque:${VER}）"
  CTX="$(mktemp -d)"
  cp bin/release/bianque-linux-amd64 bin/release/bianque-tools-linux-amd64 "${CTX}/"
  cp /etc/ssl/cert.pem "${CTX}/ca-certificates.crt"
  cp "$(go env GOROOT)/lib/time/zoneinfo.zip" "${CTX}/zoneinfo.zip"
  docker buildx build --platform linux/amd64 -t "bianque:${VER}" "${CTX}" >/dev/null
  rm -rf "${CTX}"
fi

# ── 服务器侧：备份现役 ──
echo "── 备份现役（*.bak-pre-${VER}）"
$SSH "cd $DIR && for f in bianque-linux-amd64 bianque-tools-linux-amd64; do [ -f \$f ] && cp \$f \$f.bak-pre-${VER}; done"

if [ "${MODE}" = "image" ]; then
  echo "── 拼装产物上下文 + buildx（Dockerfile.runtime，tag: bianque:${VER}）"
  CTX="$(mktemp -d)"
  cp bin/release/bianque-linux-amd64 bin/release/bianque-tools-linux-amd64 "${CTX}/"
  cp /etc/ssl/cert.pem "${CTX}/ca-certificates.crt"
  cp "$(go env GOROOT)/lib/time/zoneinfo.zip" "${CTX}/zoneinfo.zip"
  # 基镜像可用性兜底：Docker Hub 不达时直接引用内网镜像源已缓存的 alpine:3.20
  if ! docker buildx build --platform linux/amd64 -t "bianque:${VER}" \
       -f deploy/compose/Dockerfile.runtime "${CTX}" >/dev/null 2>&1; then
    echo "  alpine:3.20 直连失败，改用 daocloud 镜像源基镜像"
    sed -i.bak 's|^FROM alpine:3.20$|FROM docker.m.daocloud.io/library/alpine:3.20|' deploy/compose/Dockerfile.runtime
    docker buildx build --platform linux/amd64 -t "bianque:${VER}" \
      -f deploy/compose/Dockerfile.runtime "${CTX}" >/dev/null
    mv deploy/compose/Dockerfile.runtime.bak deploy/compose/Dockerfile.runtime
  fi
  rm -rf "${CTX}"
  echo "── 镜像传输（save | load）并 retag 现役名"
  docker save "bianque:${VER}" | $SSH "docker load"
  $SSH "docker tag bianque:${VER} bianque:local && cd $DIR && docker compose up -d --no-build bianque"
else
  echo "── rsync 二进制 + compose build"
  rsync bin/release/bianque-linux-amd64 "$REMOTE:${DIR}/bianque-linux-amd64"
  rsync tools/dist/bianque-tools-linux-amd64 "$REMOTE:${DIR}/bianque-tools-linux-amd64"
  $SSH "cd $DIR && docker compose build bianque >/dev/null && docker compose up -d bianque"
fi

# ── experts（可选开关）──
if [ "${SYNC_EXPERTS}" = "1" ]; then
  echo "── 同步 experts（--delete，先备份）"
  $SSH "cp -a ${DIR}/experts ${DIR}/experts.bak-pre-${VER}"
  rsync -r --delete experts/ "$REMOTE:${DIR}/experts/"
  # ── 插件注册表对齐（2026-10-10 实弹教训）──
  # rsync 只改文件不动 bq_plugin 登记行（215 experts 挂 ro，产品 Upgrade API 写不了盘
  # =EROFS 实证），不对齐则插件页（渲染登记行版本）显示旧版——14/15 行漂移实弹
  # （os-basics 登记 1.4.2 vs 实际 1.8.1，用户报「插件根本没更新」）。
  # 语义=Upgrade() 的登记更新输出：version/fingerprint/updated_at ← pack.yaml 实况，
  # 保留 installed_at/disabled/source/origin；IS DISTINCT FROM 幂等守卫，重跑零噪声。
  echo "── 插件注册表对齐（bq_plugin ← pack.yaml 实况）"
  {
    for d in experts/*/; do
      n="${d#experts/}"
      n="${n%/}"
      case "${n}" in _trash|_shared|_staging) continue ;; esac
      [ -f "${d}pack.yaml" ] || continue
      v="$(awk '/^version:/ {print $2; exit}' "${d}pack.yaml")"
      fp="$(shasum -a 256 "${d}pack.yaml" | awk '{print $1}')"
      [ -n "${v}" ] || continue
      printf "UPDATE bq_plugin SET version='%s', fingerprint='%s', updated_at=now() WHERE name='%s' AND (version IS DISTINCT FROM '%s' OR fingerprint IS DISTINCT FROM '%s');\n" "${v}" "${fp}" "${n}" "${v}" "${fp}"
    done
  } | $SSH "cd ${DIR} && docker compose exec -T postgres psql -U bianque -d bianque" \
    || echo "  WARN: 注册表对齐失败（登记元数据漂移——以 215 磁盘 pack.yaml 为准重跑对齐 SQL）"
fi

# ── 健康验证 ──
echo "── 健康验证（等 healthcheck）"
sleep 30
$SSH "curl -s -m 5 http://127.0.0.1:8900/health | head -c 120; echo; \
      curl -s -m 5 -o /dev/null -w 'console=%{http_code}\n' http://127.0.0.1:8900/console; \
      docker ps --format '{{.Names}} {{.Status}}' | grep 'bianque-bianque'"
echo "── 版本核对"
$SSH "docker exec bianque-bianque-1 /app/bianque -version"
echo "═══ 部署完成：${VER}（${MODE}）═══"
