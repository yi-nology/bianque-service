#!/usr/bin/env bash
# forward-215.sh — 本机 → 215 生产的端口转发（一条命令重建，别再手拼 SSH 参数）。
#
# 用法：
#   scripts/forward-215.sh            # 起（或复用）转发隧道
#   scripts/forward-215.sh --status   # 只看状态
#   scripts/forward-215.sh --stop     # 停
#   scripts/forward-215.sh --restart  # 停掉重起（隧道握手挂死时用）
#
# 转发什么：本地 127.0.0.1:8900 → 215 的 127.0.0.1:8900（扁鹊后端）。
# 起隧道之后本地有两种看法：
#   ① http://127.0.0.1:8900/console —— 215 生产控制台本体（embed 的 dist）
#   ② http://127.0.0.1:5173/          —— 本地 vite dev（web/），/api 自动代理到 ①
#
# ⭐ 为什么必须经跳板（2026-10-29 实弹，别删）：
#   215 在 10.44 段，而**开发机所在网段没有该段的路由** ⇒ 直连必 refused
#   （curl 全 000 / ssh Connection refused）。但「本机直连不通」≠「215 不可达」：
#   tailnet 的**子网路由器**（bridge-work 100.64.0.6）经 10.10.40.254 路由该段
#   ⇒ 经它可达（ssh 实弹 SSH_OK）。
#   ⇒ 跳板走 ssh config（`Host 215 10.44.129.215` 块的 ProxyJump），不写死在本
#   脚本里 —— 换开发机/换跳板只改 config 一处。
set -euo pipefail

REMOTE_HOST="${BQ_FWD_REMOTE_HOST:-root@10.44.129.215}"
LOCAL_PORT="${BQ_FWD_LOCAL_PORT:-8900}"
REMOTE_PORT="${BQ_FWD_REMOTE_PORT:-8900}"
CTL_SOCK="${BQ_FWD_CTL_SOCK:-/tmp/bq215-ctl.sock}"
# ConnectTimeout 40：215 宿主负载高时 sshd 握手慢（banner 迟来），15s 会把「慢」
# 误判成「断」（deploy-215.sh 同一实弹记录）⇒ 给足余量。
CONNECT_TIMEOUT="${BQ_FWD_CONNECT_TIMEOUT:-40}"

usage() { sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'; }

tunnel_alive() {
  # ControlMaster socket 存在 + 能复用 ⇒ 隧道还活着
  [ -S "${CTL_SOCK}" ] && ssh -S "${CTL_SOCK}" -O check root@10.44.129.215 >/dev/null 2>&1
}

stop_tunnel() {
  if tunnel_alive; then
    ssh -S "${CTL_SOCK}" -O exit root@10.44.129.215 >/dev/null 2>&1 || true
    echo "── 已停止转发"
  else
    echo "── 转发未在运行（无需停止）"
  fi
  rm -f "${CTL_SOCK}"
}

status() {
  if tunnel_alive; then
    echo "── 转发运行中：127.0.0.1:${LOCAL_PORT} → ${REMOTE_HOST}:${REMOTE_PORT}"
    curl -s -m 8 -o /dev/null -w "   后端 health=%{http_code}\n" "http://127.0.0.1:${LOCAL_PORT}/health" || true
  else
    echo "── 转发未在运行（执行 scripts/forward-215.sh 起）"
  fi
}

start_tunnel() {
  if tunnel_alive; then
    echo "── 转发已在运行（如需重建用 --restart）"
    status
    return 0
  fi
  rm -f "${CTL_SOCK}"
  # -M/-S：ControlMaster 复用 —— 后续 ssh/rsync 到 215 走同一连接，不再每次握手
  # （顺带规避「握手慢被误判成宕机」）。
  ssh -M -S "${CTL_SOCK}" -fnN \
    -o ConnectTimeout="${CONNECT_TIMEOUT}" \
    -o ServerAliveInterval=30 -o ServerAliveCountMax=3 \
    -L "127.0.0.1:${LOCAL_PORT}:127.0.0.1:${REMOTE_PORT}" \
    "${REMOTE_HOST}"
  sleep 1
  if ! tunnel_alive; then
    echo "✗ 转发启动失败：ssh 到 ${REMOTE_HOST} 不通" >&2
    echo "  查跳板是否还活着（ssh config 的 ProxyJump 目标），或临时指定：" >&2
    echo "  BQ_FWD_REMOTE_HOST=... scripts/forward-215.sh" >&2
    exit 1
  fi
  echo "── 转发已起：127.0.0.1:${LOCAL_PORT} → ${REMOTE_HOST}:${REMOTE_PORT}"
  status
}

case "${1:-}" in
  --status) status ;;
  --stop)   stop_tunnel ;;
  --restart) stop_tunnel; start_tunnel ;;
  -h|--help) usage ;;
  "")       start_tunnel ;;
  *) echo "未知参数: $1"; usage; exit 1 ;;
esac
