#!/usr/bin/env bash
# deploy-prodhome.sh — bianque → prod-home（10.10.10.20 / ARM64 rpi k3s）一条命令发版。
#
# 与 deploy-43.sh 的差别：
#   - 43 = 单机 ARM64 + SSH 直连；prod-home = 3 控制面 + 4 worker 的 ARM64 k3s，
#     Mac 已能直连 kube-apiserver（context: prod-home）与各节点 root SSH。
#   - 后端镜像只导入被 nodeSelector 钉住的节点（缺省 rpi5-021）；前端 openresty 镜像
#     复用集群既有 openresty/openresty:alpine（缺省钉在 rpi4-012），dist 走 hostPath
#     （与 43 同款「原地替换 + nginx 直读」语义，不发前端镜像）。
#
# 用法：
#   BQ_DEPLOY_VALUES=/tmp/bq-prodhome/values.yaml scripts/deploy-prodhome.sh
#   scripts/deploy-prodhome.sh --skip-build    # 复用 bin/release + tools/dist 产物
#   scripts/deploy-prodhome.sh --status        # 只看现状，零改动
#
# 值文件含密钥（OPENAI_API_KEY/credentialKey/jwtSecret），**不入仓**；
# 模板见 docs/DEPLOY_PRODHOME.md 或 deploy/helm/bianque/values.yaml 头注。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CTX="${BQ_DEPLOY_CTX:-prod-home}"
NS="${BQ_DEPLOY_NS:-bianque}"
REL="${BQ_DEPLOY_REL:-bianque}"
CHART="${BQ_DEPLOY_CHART:-${ROOT}/deploy/helm/bianque}"
VALUES="${BQ_DEPLOY_VALUES:-/tmp/bq-prodhome/values.yaml}"
BACKEND_NODE_IP="${BQ_DEPLOY_BACKEND_NODE_IP:-10.10.10.21}"   # rpi5-021（后端钉扎节点）
FRONTEND_NODE_IP="${BQ_DEPLOY_FRONTEND_NODE_IP:-10.10.10.12}" # rpi4-012（已有 openresty 镜像）
FRONTEND_DIST_DIR="${BQ_DEPLOY_FRONTEND_DIST_DIR:-/opt/bianque/web}"
NODEPORT="${BQ_DEPLOY_NODEPORT:-30613}"
SSH_OPTS="-o ConnectTimeout=10 -o ServerAliveInterval=30 -o ServerAliveCountMax=60"

log() { printf '%s\n' "── $*"; }
die() { printf '%s\n' "✗ $*" >&2; exit 1; }

if [ "${1:-}" = "--status" ]; then
  log "prod-home 现状（release=${REL} ns=${NS}）"
  kubectl --context "${CTX}" -n "${NS}" get pods -o wide 2>/dev/null || echo "(namespace ${NS} 不存在)"
  helm --kube-context "${CTX}" -n "${NS}" list 2>/dev/null || true
  exit 0
fi

cd "${ROOT}"
VER="${BQ_DEPLOY_VER:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
case "${VER}" in *dirty*) die "工作树脏（${VER}）——先提交再发版（或 BQ_DEPLOY_VER 显式钉版本）";; esac
TAG="prodhome-${VER}"
log "部署版本 ${VER}（镜像 ${TAG}）"

# ── 预检：目标节点与集群 API 都要通；不可达不烧构建窗口 ──
log "预检（api + backend ${BACKEND_NODE_IP} + frontend ${FRONTEND_NODE_IP}）"
kubectl --context "${CTX}" get --raw /readyz >/dev/null || die "集群 API 不可达（context ${CTX}）"
ssh ${SSH_OPTS} "root@${BACKEND_NODE_IP}" 'true' || die "后端节点 ${BACKEND_NODE_IP} 不可达"
ssh ${SSH_OPTS} "root@${FRONTEND_NODE_IP}" 'true' || die "前端节点 ${FRONTEND_NODE_IP} 不可达"
[ -f "${VALUES}" ] || die "缺值文件 ${VALUES}（含密钥，不入仓）"

# ── 构建（--skip-build 复用产物）──
SKIP=0
for a in "$@"; do case "$a" in --skip-build) SKIP=1 ;; esac; done
if [ "${SKIP}" != "1" ]; then
  log "构建：make release-standalone + make -C tools cross"
  make release-standalone
  make -C tools cross
fi
MAIN="bin/release/bianque-linux-arm64"
TOOL="tools/dist/bianque-tools-linux-arm64"
[ -f "${MAIN}" ] || die "缺 ${MAIN}"
[ -f "${TOOL}" ] || die "缺 ${TOOL}"

# ── 装台 + 镜像构建（Dockerfile COPY 名硬编码 amd64，arm64 产物改名装台）──
STAGE="$(mktemp -d /tmp/bqph-stage-XXXXXX)"
cp "${MAIN}" "${STAGE}/bianque-linux-amd64"
cp "${TOOL}" "${STAGE}/bianque-tools-linux-amd64"
cp /etc/ssl/cert.pem "${STAGE}/ca-certificates.crt"
cp "$(go env GOROOT)/lib/time/zoneinfo.zip" "${STAGE}/zoneinfo.zip"
if ! docker image inspect alpine:3.24.2 >/dev/null 2>&1; then
  log "拉基镜像（daocloud 别名）"
  docker pull docker.m.daocloud.io/library/alpine:3.24.2
  docker tag docker.m.daocloud.io/library/alpine:3.24.2 alpine:3.24.2
fi
log "docker build bianque:${TAG}（arm64）"
docker build -q -t "bianque:${TAG}" -f deploy/compose/Dockerfile "${STAGE}" >/dev/null

# ── save|gzip → scp → ctr import（sha 双端一致闸）──
TGZ=/tmp/bqph-image.tgz
docker save "bianque:${TAG}" | gzip > "${TGZ}"
LOCAL_SHA="$(shasum -a 256 "${TGZ}" | awk '{print $1}')"
log "镜像 tgz $(du -h "${TGZ}" | cut -f1) sha=${LOCAL_SHA:0:16}…"
scp ${SSH_OPTS} "${TGZ}" "root@${BACKEND_NODE_IP}:/tmp/bqph-image.tgz"
REMOTE_SHA="$(ssh ${SSH_OPTS} "root@${BACKEND_NODE_IP}" 'sha256sum /tmp/bqph-image.tgz' | awk '{print $1}')"
[ "${LOCAL_SHA}" = "${REMOTE_SHA}" ] || die "sha 双端不一致"

log "ctr 导入（${BACKEND_NODE_IP}）"
ssh ${SSH_OPTS} "root@${BACKEND_NODE_IP}" "gzip -dc /tmp/bqph-image.tgz | k3s ctr -n k8s.io images import - >/dev/null; k3s ctr -n k8s.io images ls | grep -F '${TAG}' | head -1"

# ── 前端 dist 上传（hostPath 原地替换；先解到临时目录再整体换）──
DIST_DIR="${BQ_DEPLOY_DIST_DIR:-${ROOT}/../bianque-frontend/dist}"
[ -f "${DIST_DIR}/index.html" ] || die "缺 ${DIST_DIR}/index.html——先在 bianque-frontend 跑 npm run build"
DIST_TGZ=/tmp/bqph-dist.tgz
tar czf "${DIST_TGZ}" -C "${DIST_DIR}" .
scp ${SSH_OPTS} "${DIST_TGZ}" "root@${FRONTEND_NODE_IP}:/tmp/bqph-dist.tgz"
ssh ${SSH_OPTS} "root@${FRONTEND_NODE_IP}" "set -e; mkdir -p '${FRONTEND_DIST_DIR}'; rm -rf '${FRONTEND_DIST_DIR}.new'; mkdir -p '${FRONTEND_DIST_DIR}.new'; tar xzf /tmp/bqph-dist.tgz -C '${FRONTEND_DIST_DIR}.new'; rm -rf '${FRONTEND_DIST_DIR}.old'; [ -d '${FRONTEND_DIST_DIR}' ] && mv '${FRONTEND_DIST_DIR}' '${FRONTEND_DIST_DIR}.old' || true; mv '${FRONTEND_DIST_DIR}.new' '${FRONTEND_DIST_DIR}'; echo dist-ok \$(ls '${FRONTEND_DIST_DIR}' | wc -l) files"

# ── helm 安装/升级 + 健康闸 ──
kubectl --context "${CTX}" get ns "${NS}" >/dev/null 2>&1 || kubectl --context "${CTX}" create ns "${NS}"
log "helm upgrade --install ${REL}"
helm --kube-context "${CTX}" upgrade --install "${REL}" "${CHART}" -n "${NS}" \
  -f "${VALUES}" --set image.tag="${TAG}" --wait --atomic --timeout 12m | tail -3

log "健康闸取证"
POD="$(kubectl --context "${CTX}" -n "${NS}" get pods -o name | grep -v web | head -1)"
kubectl --context "${CTX}" -n "${NS}" exec "${POD}" -- ./bianque -version 2>/dev/null | head -1 || true
kubectl --context "${CTX}" -n "${NS}" exec "${POD}" -- wget -qO- http://127.0.0.1:8900/readyz || die "readyz 未通过"
echo
log "前端入口：http://${BACKEND_NODE_IP}:${NODEPORT}（任一节点 IP 的 NodePort 均可）"
log "回滚：helm --kube-context ${CTX} upgrade ${REL} ${CHART} -n ${NS} -f ${VALUES} --set image.tag=<旧tag>"