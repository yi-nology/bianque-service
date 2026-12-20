#!/usr/bin/env bash
# deploy-43.sh — 43（10.60.226.43）bianque helm 发版一条命令。
#
# 用法：
#   scripts/deploy-43.sh                # 全流程（预检→构建→镜像→传输→导入→helm→健康闸）
#   scripts/deploy-43.sh --skip-build   # 复用 bin/release 现有产物
#   scripts/deploy-43.sh --status       # 只看现状，零改动
#
# 路由真相（2026-11-30 实弹勘订）：
#   - 43 = 10.60.226.43（ubuntu-2404-k3s-master01），唯一活路由 = 215 跳板
#     （ssh config `Host k3s43` → ProxyJump 10.44.129.215 → bridge-work 100.64.0.6）。
#     bridge-work offline ⇒ 215 断 ⇒ 43 断（三连断同因：子网路由器掉线）。
#   - ⚠ 名字陷阱：~/.kube/config-k3s43 指向 rpi 集群（10.10.10.20:6443 = rpi5-021，
#     经 tnode10 100.64.0.1 可达）——那是 ARM64 测试集群，不是 bianque 43，上面零
#     bianque release。别拿它当 43。
#
# 配方（2026-11-30 rev43 实弹验证；2026-12-11 rev94 两坑订正）：
#   Mac 四件套（make release-standalone + make -C tools cross + 证书束 + zoneinfo）
#   → 装台改名（Dockerfile COPY 名硬编码 amd64，arm64 产物改名装台）
#   → alpine:3.24.2 钉版（docker.io 不通 → daocloud 别名拉取回填 tag）
#   → docker build -f deploy/compose/Dockerfile → save|gzip → scp（sha 双端一致闸）
#   → ctr -n k8s.io import → **ghcr 名重打**（chart 0.24.0 渲染
#     ghcr.io/yi-nology/bianque-service:<tag>，本地导入名 docker.io/library/bianque
#     对不上 ⇒ ImagePullBackOff ⇒ --wait 超时回滚，rev88/90/92 三连实弹）→
#     **helm 前先从部署仓同步 chart 到 /root/bq-chart**（节点上残留 0.2.3 老 chart
#     时升级=模板倒退，readyz 永不过——同因二次实弹）→
#     helm upgrade bianque -n bianque /root/bq-chart
#     --reuse-values --set image.tag=master-<sha> --wait --atomic
#   （helm upgrade 必须带 chart 路径 /root/bq-chart——"requires 2 arguments" 实弹在案；
#     43 的 helm 不认 --rollback-on-failure，只认 --atomic）
#   ⚠ 集群在 GHCR 镜像 + chart 0.24.0 形态后，本地直发必须走本脚本（两坑已修），
#     不要手工 helm upgrade /root/bq-chart——老 chart 残留是默认态。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# 路由缺省订正（2026-12-20 实弹）：k3s43（经 215 跳板 ProxyJump）banner 交换超时断；
# k3s43-work（bridge-work 100.64.0.6 直跳）实测通。缺省走活路，215 恢复后可随时
# 用 BQ_DEPLOY_REMOTE=k3s43 切回。
REMOTE="${BQ_DEPLOY_REMOTE:-k3s43-work}"
NS="${BQ_DEPLOY_NS:-bianque}"
REL="${BQ_DEPLOY_REL:-bianque}"
CHART="${BQ_DEPLOY_CHART:-/root/bq-chart}"
NODE_IP="${BQ_DEPLOY_NODE_IP:-10.60.226.43}"
CT="${BQ_DEPLOY_CONNECT_TIMEOUT:-45}"
KEEPALIVE="-o ServerAliveInterval=30 -o ServerAliveCountMax=60"
SSH_OPTS="-o ConnectTimeout=${CT} ${KEEPALIVE}"

log() { printf '%s\n' "── $*"; }
die() { printf '%s\n' "✗ $*" >&2; exit 1; }

if [ "${1:-}" = "--status" ]; then
  log "43 现状（release=${REL} ns=${NS}）"
  ssh $SSH_OPTS "${REMOTE}" "export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; helm list -n ${NS}; kubectl -n ${NS} get pods -o wide | head -3; ctr -n k8s.io images ls | grep bianque | tail -3"
  exit 0
fi

cd "${ROOT}"
VER="${BQ_DEPLOY_VER:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
case "${VER}" in *dirty*) die "工作树脏（${VER}）——先提交再发版";; esac
TAG="master-${VER}"
log "部署版本 ${VER}（镜像 ${TAG}）"

# ── 预检（先于构建；不可达=路由没恢复，不是发版失败）──
log "预检（ConnectTimeout=${CT}s——慢握手别误判成宕机，批549 纪律）"
ssh $SSH_OPTS "${REMOTE}" 'true' || die "43 不可达（经 215 跳板链）——先修路由（bridge-work/215）再跑"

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

# ── 装台 + 基镜像 + 构建 ──
STAGE="$(mktemp -d /tmp/bq43-stage-XXXXXX)"
cp "${MAIN}" "${STAGE}/bianque-linux-amd64"
cp "${TOOL}" "${STAGE}/bianque-tools-linux-amd64"
cp /etc/ssl/cert.pem "${STAGE}/ca-certificates.crt"
cp "$(go env GOROOT)/lib/time/zoneinfo.zip" "${STAGE}/zoneinfo.zip"
if ! docker image inspect alpine:3.24.2 >/dev/null 2>&1; then
  log "拉基镜像（daocloud 别名）"
  docker pull docker.m.daocloud.io/library/alpine:3.24.2
  docker tag docker.m.daocloud.io/library/alpine:3.24.2 alpine:3.24.2
fi
log "docker build bianque:${TAG}"
docker build -q -t "bianque:${TAG}" -f deploy/compose/Dockerfile "${STAGE}" >/dev/null

# ── save|gzip + 传输 + sha 双端一致闸 ──
TGZ=/tmp/bq43-image.tgz
docker save "bianque:${TAG}" | gzip > "${TGZ}"
LOCAL_SHA="$(shasum -a 256 "${TGZ}" | awk '{print $1}')"
log "镜像 tgz $(du -h "${TGZ}" | cut -f1) sha=${LOCAL_SHA:0:16}…"
scp $SSH_OPTS "${TGZ}" "${REMOTE}:/tmp/bq43-image.tgz"
REMOTE_SHA="$(ssh $SSH_OPTS "${REMOTE}" 'sha256sum /tmp/bq43-image.tgz' | awk '{print $1}')"
[ "${LOCAL_SHA}" = "${REMOTE_SHA}" ] || die "sha 双端不一致"

# ── 导入 + ghcr 名重打 + chart 同步 + helm 发版 + 健康闸 ──
log "ctr 导入 + helm upgrade"
# chart 单源 = 部署仓 helm/bianque（服务仓内 deploy/helm/bianque 是 0.1.0 桩）：
# 节点上 /root/bq-chart 默认残留老 chart（0.2.3 时代）——helm 前强制同步，否则
# 升级会把模板倒退回老 chart（rev88/90 实弹：readyz 永不过 ⇒ 超时回滚）。
# 布局两态探测：服务仓与部署仓同级（my_project/bianque-deploy）或嵌套
# （my_project/bianque/bianque-deploy）——2026-12-11 实弹：默认路径少算一层 die 了。
CHART_SRC="${BQ_DEPLOY_CHART_SRC:-}"
if [ -z "${CHART_SRC}" ]; then
  for cand in "${ROOT}/../bianque-deploy/helm/bianque" "${ROOT}/../../bianque-deploy/helm/bianque"; do
    if [ -f "${cand}/Chart.yaml" ]; then CHART_SRC="${cand}"; break; fi
  done
fi
[ -n "${CHART_SRC}" ] && [ -f "${CHART_SRC}/Chart.yaml" ] || die "部署仓 chart 不在 ../bianque-deploy 与 ../../bianque-deploy——用 BQ_DEPLOY_CHART_SRC 指定"
REMOTE_CVER="$(ssh $SSH_OPTS "${REMOTE}" 'grep -E "^version:" /root/bq-chart/Chart.yaml 2>/dev/null | awk "{print \$2}"')"
LOCAL_CVER="$(awk '/^version:/{print $2}' "${CHART_SRC}/Chart.yaml")"
if [ "${REMOTE_CVER}" != "${LOCAL_CVER}" ]; then
  log "chart 同步：远端 ${REMOTE_CVER:-缺失} → ${LOCAL_CVER}"
  tar czf "${STAGE}/bq-chart.tgz" -C "$(dirname "${CHART_SRC}")" "$(basename "${CHART_SRC}")"
  scp $SSH_OPTS "${STAGE}/bq-chart.tgz" "${REMOTE}:/tmp/bq-chart.tgz"
  ssh $SSH_OPTS "${REMOTE}" "cd /root && rm -rf bq-chart && tar xzf /tmp/bq-chart.tgz && mv \$(basename ${CHART_SRC}) bq-chart"
fi
# 镜像名重打：chart 0.24.0 渲染 ghcr.io/yi-nology/bianque-service:<tag>，而本地
# 导入名是 docker.io/library/bianque:<tag>——不重打 = ImagePullBackOff（rev92 实弹：
# --wait 15m 仍超时回滚；重打后 IfNotPresent 直取本地，秒级 Ready）。
ssh $SSH_OPTS "${REMOTE}" "gzip -dc /tmp/bq43-image.tgz | ctr -n k8s.io images import - >/dev/null; \
  ctr -n k8s.io images tag docker.io/library/bianque:${TAG} ghcr.io/yi-nology/bianque-service:${TAG} 2>/dev/null || true; \
  ctr -n k8s.io images ls | grep ${TAG} | head -1; \
  export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; \
  helm upgrade ${REL} -n ${NS} ${CHART} --reuse-values --set image.tag=${TAG} --wait --atomic --timeout 12m | tail -2"

log "健康闸取证"
ssh $SSH_OPTS "${REMOTE}" "export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; \
  POD=\$(kubectl -n ${NS} get pods -o name | grep -v web | head -1); \
  PODVER=\$(kubectl -n ${NS} exec \${POD} -- ./bianque -version 2>/dev/null | head -1); \
  echo pod-version=\${PODVER}; \
  case \"\${PODVER}\" in *\"${VER}\"*) echo version-gate-ok ;; *) \
    echo '版本失配——同提交重发=同镜像 tag=helm 零变化不滚动（批726 实弹事故），强制滚动重启'; \
    kubectl -n ${NS} rollout restart deployment; kubectl -n ${NS} rollout status deployment --timeout=180s; \
    POD=\$(kubectl -n ${NS} get pods -o name | grep -v web | head -1); \
    kubectl -n ${NS} exec \${POD} -- ./bianque -version | head -1; \
  ;; esac; \
  kubectl -n ${NS} exec \${POD} -- wget -qO- http://127.0.0.1:8900/readyz; echo"

log "完成：rev+1 已上。回滚=helm upgrade ${REL} -n ${NS} ${CHART} --reuse-values --set image.tag=<旧tag>（旧镜像 ctr 仍在）"
log "实弹断面提示：temperature（tcpdump 抓 9080 看 temperature 键）+ MCP 启停（POST /api/v1/mcp/enabled）"
