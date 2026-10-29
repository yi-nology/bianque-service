#!/usr/bin/env bash
# e2e-linux-container.sh — 在 **Linux 容器**里跑整套 e2e（批次四百六十七）。
#
# ⭐ 为什么需要它：`bianque-pending.md` 的 P0 首项「真机交付验收记录」要求
# 「目标 Linux 上 A1/A12/A16 + RSS<150MB 记录」——而 e2e 平时只在**开发机（macOS）**
# 上跑 ⇒ 这条验收项一直盖不了章。容器即 Linux（arm64，与发布产物同架构）⇒
# 「Linux 上的二进制 + 运行时」这一面能真正验到（与 macOS 跑法互补，不是替代）。
#
# ⭐ **编译的是干净 worktree 的 HEAD，不是主工作树**（纪律同 `deploy-215.sh`）：
#   主工作树常有**并发会话的在途改动**（本轮实弹：另一会话正在改
#   `biz/model/expert` ⇒ 半成品状态下 `go build` 报
#   `could not import biz/model/asset` / `undefined: expert.CreateExpertReq`）
#   ⇒ 容器跑法必须自建 detached worktree 编 HEAD，否则测的不是 HEAD。
#
# 用法：
#   scripts/e2e-linux-container.sh                        # 全量（端口 8988）
#   BQ_E2E_PORT=8989 scripts/e2e-linux-container.sh       # 换端口（并发跑时）
#   BQ_E2E_IMAGE=<镜像> scripts/e2e-linux-container.sh    # 换底镜像
#   BQ_E2E_QUIET=1 scripts/e2e-linux-container.sh        # 安静模式（逐条进留痕文件）
#   BQ_E2E_KEEP_WT=1 scripts/e2e-linux-container.sh      # 保留 worktree（排障用）
#
# ⭐ 底镜像**优先用本地已有**（构建机镜像源常不可达 ⇒ 拉不动就白跑）；
#   依赖（bash/curl/sqlite/python3/git/procps/lsof）装进一个本地派生镜像，缓存复用。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BASE_IMAGE="${BQ_E2E_IMAGE:-docker.m.daocloud.io/library/golang:1.27-alpine}"
IMAGE="${BQ_E2E_CONTAINER_IMAGE:-bianque-e2e-linux:local}"
PORT="${BQ_E2E_PORT:-8988}"
NAME="bianque-e2e-linux-$PORT"

# ── 派生镜像（一次性，缓存复用）──
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "── 构建 e2e 容器镜像（底镜像 ${BASE_IMAGE}）"
  cat > "${TMPDIR:-/tmp}/Dockerfile.e2e-linux" <<EOF
FROM ${BASE_IMAGE}
# lsof 要装：e2e 的 kill_port 靠它定位占端口进程（脚本侧已加空输入保护，
# 但容器里仍需 lsof 才能让「端口占用守卫」真正生效）。
RUN apk add --no-cache bash curl sqlite python3 git procps lsof
EOF
  docker build -t "$IMAGE" -f "${TMPDIR:-/tmp}/Dockerfile.e2e-linux" "$ROOT"
else
  echo "── 复用已有镜像 ${IMAGE}"
fi

# ── 端口占用守卫（与 AGENTS.md 的端口纪律一致：外层选 8977+，不踩他人实例）──
if lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; then
  echo "FATAL: 端口 ${PORT} 已被占用——换 BQ_E2E_PORT（勿踩他人实例）" >&2
  exit 1
fi

# ── 干净 worktree（编 HEAD，不编在途改动）──
WT="${BQ_E2E_WORKTREE:-${TMPDIR:-/tmp}/bq-e2e-wt-$PORT}"
if [ "${BQ_E2E_KEEP_WT:-0}" != "1" ]; then
  git -C "$ROOT" worktree remove --force "$WT" 2>/dev/null || true
  git -C "$ROOT" worktree prune
  git -C "$ROOT" worktree add --detach "$WT" HEAD >/dev/null
  echo "── 干净 worktree：${WT}（HEAD=$(git -C "${WT}" rev-parse --short HEAD)）"
else
  echo "── 复用 worktree：$WT"
fi

cleanup() {
  if [ "${BQ_E2E_KEEP_WT:-0}" != "1" ]; then
    git -C "$ROOT" worktree remove --force "$WT" 2>/dev/null || true
    git -C "$ROOT" worktree prune
  fi
}
trap cleanup EXIT

echo "── 容器内跑 e2e（Linux/${PORT}）"
# ⭐ 模块缓存：直接用**宿主真实缓存**（GOMODCACHE）——仓内 `.gomodcache-mavis/` 是一堆
#   指向真实缓存的**符号链接**，容器里链接目标不存在 ⇒ Go 报
#   `mkdir .../gopkg.in: file exists`（构建直接失败）。
#   ⭐ worktree 是新目录 ⇒ 没有 `.gomodcache-mavis` ⇒ 干脆直接用真实缓存路径。
# ⭐ -buildvcs=false：worktree 的 .git 是**文件**（指向宿主绝对路径），容器里该路径
#   不存在 ⇒ Go 的 VCS 版本戳会失败（`error obtaining VCS status: exit status 128`）
#   ⇒ 显式关掉（e2e 不断言二进制版本，无副作用）。
MODCACHE="$(cd "$ROOT" && go env GOMODCACHE)"
LOGDIR="${BQ_E2E_LOGDIR:-${TMPDIR:-/tmp}/bianque-e2e-linux-$PORT}"
mkdir -p "$LOGDIR"
docker run --rm \
  --name "$NAME" \
  -u "$(id -u):$(id -g)" \
  -e HOME=/tmp \
  -e TMPDIR=/tmp \
  -v "$WT:/repo" \
  -v "$MODCACHE:$MODCACHE" \
  -v "$LOGDIR:/tmp" \
  -w /repo \
  -e GOMODCACHE="$MODCACHE" \
  -e GOCACHE=/tmp/gocache \
  -e GOPROXY="${BQ_E2E_GOPROXY:-https://goproxy.cn,direct}" \
  -e GOFLAGS="-mod=mod -buildvcs=false" \
  -e BQ_E2E_PORT="$PORT" \
  -e BQ_E2E_QUIET="${BQ_E2E_QUIET:-1}" \
  -e BQ_E2E_DATA="${BQ_E2E_DATA:-data-e2e-$PORT}" \
  "$IMAGE" \
  bash scripts/e2e-acceptance.sh
RC=$?

echo "── 容器 e2e 退出码：${RC}"
echo "── 逐条留痕：${LOGDIR}/bianque-e2e-${PORT}-assert.log"
exit "$RC"
