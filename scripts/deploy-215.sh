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
# BQ_DEPLOY_JUMP：可选跳板（如 root@100.64.0.6）。缺省=直连（行为不变）。
#
# ⭐ 为什么需要它：215 在 10.44 段，而**开发机所在网段没有该段的路由**（本机
# `netstat -rn` 只有 default）⇒ 直连必超时。但「本机直连不通」≠「215 不可达」：
# tailnet 的**子网路由器**（如 bridge-work，宣告 10.10.40.0/24）本身就是到 10.44 段的
# 下一跳（它经 10.10.40.254 路由该段）⇒ 经跳板可达。
# ⇒ 纪律：「不可达」是**相对某条路径**的结论；发版脚本要能表达**多条路径**。
JUMP="${BQ_DEPLOY_JUMP:-}"
# BQ_DEPLOY_CONNECT_TIMEOUT：SSH 连接/握手超时（秒；缺省 40）。
#
# ⭐ 为什么要有它（2026-10-29 实弹）：215 的宿主用户态负载高时，**sshd 会话前
# 握手慢**——TCP 已连上但 banner 迟迟不来，15s 超时把它判成「连不上」，于是
# 误判成「主机下线」。实测：同一条路径 ConnectTimeout=15 失败、=40 成功
# （`Authenticated to 10.44.129.215 (via proxy) using "publickey"`）。
# ⇒ 超时值不够大会把「慢」误读成「断」，白丢一次排障窗口。
# ⇒ 缺省抬到 40：**显式 -o ConnectTimeout 会盖掉 ~/.ssh/config 里的同名项**，
#   这里给的值就是最终生效值（给 15 就等于主动踩「慢握手=宕机」那个坑）。
CONN_TIMEOUT="${BQ_DEPLOY_CONNECT_TIMEOUT:-40}"
# ⭐ SSH 保活（2026-11-12 实弹）：本机→215 走 tailnet DERP 中继，链路**突发型**——
# 实测速率在 46KB/s ↔ 1.8MB/s 之间反复塌陷；空闲/停滞期若没有保活包，中间设备会
# 静默丢掉这条 TCP ⇒ rsync 侧表现为「server not responding」。
# ⇒ 显式开保活（间隔/次数都可配），让「链路活着但慢」与「链路死了」可区分。
KEEPALIVE="-o ServerAliveInterval=${BQ_DEPLOY_KEEPALIVE_INTERVAL:-30} -o ServerAliveCountMax=${BQ_DEPLOY_KEEPALIVE_COUNT:-60}"
# ⭐ rsync 的 I/O 超时（2026-11-12 实弹）：openrsync 默认 I/O 超时远小于本链路的
# 实际传输耗时（116MB 二进制在本链路上实测需数十分钟，注释里早有「裸传 109MB
# 用了 37 分钟」的旧记录）⇒ 默认超时必然击穿，实弹报「Timeout, server not
# responding」并中断。⇒ 显式抬到 3600s（可用环境变量调）。
RSYNC_TIMEOUT="${BQ_DEPLOY_RSYNC_TIMEOUT:-3600}"
if [ -n "${JUMP}" ]; then
  SSH="ssh -o ProxyJump=${JUMP} -o ConnectTimeout=${CONN_TIMEOUT} ${KEEPALIVE} ${REMOTE}"
  # RSYNC_RSH 环境变量携带 ssh 参数（-e 拼多参数会被 rsync 当源路径，实弹在案）
  export RSYNC_RSH="ssh -o ProxyJump=${JUMP} -o ConnectTimeout=${CONN_TIMEOUT} ${KEEPALIVE}"
  echo "── 跳板：${JUMP}（连接超时 ${CONN_TIMEOUT}s）"
else
  # ⚠️ 缺省**不要**再传 `-o ProxyJump=none`（2026-10-29 实弹修正）：
  #   那个写法会**抹掉** ~/.ssh/config 里 215 的 ProxyJump ⇒ 本机网段无 10.44 路由时
  #   必 Connection refused（脚本原本的「缺省=直连」在本机视角根本不成立）。
  #   改成让 ssh 自己读 config（config 的 `Host 215 10.44.129.215` 块已配子网
  #   路由器跳板），并把**实际生效**的跳板打出来排障。
  SSH="ssh -o ConnectTimeout=${CONN_TIMEOUT} ${KEEPALIVE} ${REMOTE}"
  # RSYNC_RSH 环境变量携带 ssh 参数（-e 拼多参数会被 rsync 当源路径，实弹在案）
  export RSYNC_RSH="ssh -o ConnectTimeout=${CONN_TIMEOUT} ${KEEPALIVE}"
    # NOTE two traps in this line (2026-11-09 live: the gate stub run made the script exit 255 with ZERO output):
  #   (1) awk with exit is a hit-and-exit consumer => it can SIGPIPE(141) the upstream ssh
  #       => under pipefail the whole pipeline fails => set -e kills the script SILENTLY (no output).
  #       Fix = drop the awk exit (let it read all input).
  #   (2) ssh -G failing on its own (config parse error) must not kill the deploy script
  #       either => fall back to a `|| true`-style guard and record an empty jump.
  EFFECTIVE_JUMP="$(ssh -G -o ConnectTimeout=1 ${REMOTE} 2>/dev/null | awk '/^proxyjump /{print $2}')" || EFFECTIVE_JUMP=""
  echo "── 跳板：${EFFECTIVE_JUMP:-（无，直连）}（连接超时 ${CONN_TIMEOUT}s；来自 BQ_DEPLOY_JUMP 或 ssh config）"
fi

MODE="rsync"; SYNC_EXPERTS=0
for a in "$@"; do
  case "$a" in
    --image) MODE="image" ;;
    --experts) SYNC_EXPERTS=1 ;;
    *) echo "未知参数: ${a}（支持 --image / --experts）"; exit 1 ;;
  esac
done

cd "${ROOT}"
# ⚠️ 版本号有两个来源：① **二进制内嵌的**（Makefile LDFLAGS 戳）② **本仓 HEAD**。
#   BQ_DEPLOY_SKIP_BUILD=1 时两者可以不同（产物来自上一次构建）⇒ 版本核对必须比对
#   **产物真正携带的版本**，否则门禁会拿 HEAD 去对旧产物 ⇒ 假红。
#   ⇒ 允许用 BQ_DEPLOY_VER 显式声明「本次产物的版本」；缺省**与 Makefile VERSION
#     同源**（git describe --tags --always --dirty）——版本闸是精确比对，戳形错位
#     即假红（2026-11-26 实弹：二进制带 v0.2.0-35-g417be78a，脚本期望 417be78a，
#     部署实质成功却判红）。仓打 tag 后 describe 形态≠裸短 sha，两侧必须同形。
VER="${BQ_DEPLOY_VER:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
echo "── 部署版本 ${VER}（模式: ${MODE}）"

# ── 连通性预检（批次五百四十九）──
# 目标不可达是发版**前**就能知道的事。此前脚本先花约 5 分钟交叉编译（+ 控制台构建），
# 才在**第一步远端备份**处失败 ⇒ 白烧构建窗口；且失败只有一句
# "Connection timed out during banner exchange"（读者无从分辨是跳板/目标/握手/认证
# 四种成因中的哪一种，而它们的修法完全不同）。
#
# 形态纪律：这里只做**取样**（各阶段探测的执行），**判定**（什么算通过、什么成因）
# 在 scripts/lib/deploy-preflight.sh（纯函数）——与 check-deploy-preflight.sh 同一入口，
# 生产代码与门禁走同一条判定路径（复制的判定会随脚本漂移）。
#
# 三段取样：
#   ① 跳板可达：ssh 到跳板跑一条空命令（结构判据＝退出码）
#   ② 目标 22 端口（**跳板视角**）：在跳板上做纯 TCP connect（bash /dev/tcp）——
#      为什么必须跳板视角：本机所在网段**没有** 10.44 段的路由（直连必超时），
#      从本机探端口得到的是**假阴性**；真实可达性只存在于「跳板 → 目标」这一跳。
#      用纯 TCP connect（不读 sshd banner）⇒ 「握手慢」与「端口不通」可分辨。
#   ③ ssh 握手：用与发版**完全相同**的 ssh 参数跑一次真连接（分类靠 OpenSSH 稳定诊断）
#
# ⚠️ 取样失败**不等于**不通：探针不可用（跳板无 bash / 本机无 nc）⇒ 记 na，
#    绝不硬编成因（na 时判定面不得断言任何「已通」的事实）。
PREFLIGHT_TIMEOUT="${BQ_DEPLOY_PREFLIGHT_TIMEOUT:-8}"
PREFLIGHT_JUMP="${JUMP:-${EFFECTIVE_JUMP:-}}"
# ⚠️ ssh -G 输出的 proxyjump 形如 root@[100.64.0.6]（方括号是 ssh 的展示形式）——
#    直接当 ssh 目标会「Could not resolve hostname [100.64.0.6]」（实弹）⇒ 剥掉。
PREFLIGHT_JUMP="${PREFLIGHT_JUMP//[/}"
PREFLIGHT_JUMP="${PREFLIGHT_JUMP//]/}"
PREFLIGHT_TARGET="${REMOTE##*@}"
# 目标端口：REMOTE 形态 user@host 或 user@host:port（缺省 22）。
PREFLIGHT_PORT="22"
case "${PREFLIGHT_TARGET}" in
  *:*) PREFLIGHT_PORT="${PREFLIGHT_TARGET##*:}"; PREFLIGHT_TARGET="${PREFLIGHT_TARGET%%:*}" ;;
esac
# 跳板链（ProxyJump 可能是 a,b 形态）：链式跳板无法用单跳语义判定 ⇒ 记 na，
# 交由第三段 ssh 握手的真实诊断归因（不硬编成因）。
PREFLIGHT_CHAIN=0
case "${PREFLIGHT_JUMP}" in *,*) PREFLIGHT_CHAIN=1 ;; esac
PROBE_SSH="ssh -o BatchMode=yes ${SSH#ssh }"

preflight_jump_state() {
  local st="na"
  # ⚠️ 不用 `[ cond ] && { ...; return; }` 短路写法：set -e 下整个 AND 列表返回非零
  #    会让脚本提前退出（实弹：门禁 ⑮ 的 stub 跑批在预检段就死了，误判成「预检拦下」）。
  if [ "${PREFLIGHT_CHAIN}" = "1" ]; then
    echo na; return 0
  fi
  if [ -z "${PREFLIGHT_JUMP}" ]; then
    echo na; return 0
  fi
  if ssh -o BatchMode=yes -o ConnectTimeout="${CONN_TIMEOUT}" "${PREFLIGHT_JUMP}" true >/dev/null 2>&1; then
    st=ok
  else
    st=fail
  fi
  echo "${st}"
}

preflight_tcp_state() {
  local st="na" rc=0
  if [ "${PREFLIGHT_CHAIN}" = "1" ]; then
    echo na; return 0
  fi
  if [ -n "${PREFLIGHT_JUMP}" ]; then
    # 跳板侧纯 TCP connect：退出码 0=连通；124=超时（丢包/防火墙）；1=拒绝（主机在、
    # 22 没监听）；127 等=探针不可用（跳板没 timeout/bash）⇒ na。
    ssh -o BatchMode=yes -o ConnectTimeout="${CONN_TIMEOUT}" "${PREFLIGHT_JUMP}" \
      "timeout ${PREFLIGHT_TIMEOUT} bash -c 'exec 3<>/dev/tcp/${PREFLIGHT_TARGET}/${PREFLIGHT_PORT}'" >/dev/null 2>&1 || rc=$?
    case "${rc}" in
      0) st=ok ;;
      1|124) st=fail ;;
      *) st=na ;;
    esac
  else
    # 无跳板 ⇒ 本机视角（nc -z：0=通；非 0=不通；无 nc ⇒ na）
    if command -v nc >/dev/null 2>&1; then
      if nc -z -w "${PREFLIGHT_TIMEOUT}" "${PREFLIGHT_TARGET}" "${PREFLIGHT_PORT}" >/dev/null 2>&1; then
        st=ok
      else
        st=fail
      fi
    fi
  fi
  echo "${st}"
}

echo "── 连通性预检（跳板 / 目标 22 / ssh 握手）"
_pre_jump="$(preflight_jump_state)"
_pre_tcp="$(preflight_tcp_state)"
_pre_ssh="na"
_pre_raw=""
if [ "${_pre_jump}" != "fail" ] && [ "${_pre_tcp}" != "fail" ]; then
  # 前两段通了才值得做真握手（前两段已失败时握手只会重复报同一个错、白等一个超时）
  if _pre_raw="$(${PROBE_SSH} "true" 2>&1)"; then
    _pre_ssh=ok
  else
    _pre_ssh=fail
  fi
fi
# shellcheck source=scripts/lib/deploy-preflight.sh
source "${ROOT}/scripts/lib/deploy-preflight.sh"
if ! deploy_preflight_verdict "${_pre_jump}" "${_pre_tcp}" "${_pre_ssh}" "${_pre_raw}"; then
  echo "❌ 连通性预检未通过——发版中止，未对服务器做任何改动" >&2
  exit 1
fi

# ── 发版静默窗（批次二百八十四）──
# 杀旧起新前等待在途轮收敛：running 会话清零（或超时）再动容器——硬杀在途轮次是
# 「会话卡 running + 后继输入排队死锁」的事故面（sess-1010 在案）。探测走 psql 直查
#（脚本已有该通道，免 JWT）。超时不阻断发版：启动孤儿对账（RecoverBootOrphans）
# 兜底定性；waiting_approval 不在排水面（等人决策，重启后 RecoverApproved 重入）。
# BQ_DEPLOY_DRAIN_TIMEOUT=0 可关（秒；缺省 600）。
drain_running() {
  local tmo="${BQ_DEPLOY_DRAIN_TIMEOUT:-600}" waited=0 n
  [ "${tmo}" -le 0 ] 2>/dev/null && { echo "  （排水窗已关闭 BQ_DEPLOY_DRAIN_TIMEOUT=0）"; return 0; }
  while :; do
    n="$($SSH "cd $DIR && docker compose exec -T postgres psql -U bianque -d bianque -tAc \"SELECT count(*) FROM bq_session WHERE status='running'\"" 2>/dev/null || echo "")"
    case "${n}" in
      ''|*[!0-9]*) echo "  WARN: 排水探测失败（psql 不可达），跳过等待直接发版"; return 0 ;;
    esac
    [ "${n}" -eq 0 ] && { echo "── 发版静默窗：在途 running 会话已清零"; return 0; }
    [ "${waited}" -ge "${tmo}" ] && { echo "  WARN: 排水超时（${tmo}s 仍有 ${n} 个 running）——继续发版，启动对账兜底"; return 0; }
    echo "  排水中：running=${n}（已等 ${waited}s/${tmo}s）"
    sleep 10; waited=$((waited + 10))
  done
}

# ── 本地构建 ──
# 构建产物路径**单源**（批次三百八十六实弹修复）：rsync 与 --image 两模式曾各写
# 一份字面量，镜像模式把工具二进制写成 bin/release/…（实际在 tools/dist/）⇒
# `--image` 模式**从未跑通过**（一跑就 cp: No such file or directory）。
# 路径单源化 ⇒ 两模式不可能再分叉。
# ⭐ 产物路径**可覆盖**（BQ_DEPLOY_REL_BIN / BQ_DEPLOY_TOOLS_BIN，2026-11-12 实弹）：
#   门禁要真跑一遍 rsync 路径（判定「发版到底同步了什么」），但 CI/fresh clone 上
#   **没有**预构建产物（release-standalone 不在 CI 门禁面里）⇒ 门禁若依赖真实产物，
#   在 CI 上必然红（本地有 ⇒ CI 没有 ⇒ 两地结论不一致 ⇒ 门禁的结论不可复现）。
#   ⇒ 门禁用**占位产物**跑通整条路径（文件名保持真实 basename ⇒「同步了什么」的
#   判据依然成立），且**不往仓内写任何文件**。
#   缺省仍是仓内真实路径（产物路径单源不被破坏）。
REL_BIN="${BQ_DEPLOY_REL_BIN:-bin/release/bianque-linux-amd64}"
TOOLS_BIN="${BQ_DEPLOY_TOOLS_BIN:-tools/dist/bianque-tools-linux-amd64}"
CERT_BIN="/etc/ssl/cert.pem"
ZONE_BIN="$(go env GOROOT)/lib/time/zoneinfo.zip"

# 运行时定义（Dockerfile + compose）**单源**在 deploy/compose/：rsync 路径把它同步到 215，
# --image 路径本地构建用同一份 ⇒ 两条发版路径的运行时**逐字节同源**。
#
# 批次三百八十七实弹：此前 rsync 路径**只传两个二进制**，215 上构建用的 Dockerfile 与
# compose 是手工副本 ⇒ 仓库侧任何运行时改动对生产都是**空操作**。实证：仓库 compose 早已
# 把健康探针从 /health 改成 /readyz（台账 §4.3 记「全部已落」），而 215 上仍是 /health
# ⇒ **台账那行是假的**。同步面补齐后它才真。
RUNTIME_DOCKERFILE="deploy/compose/Dockerfile"
RUNTIME_COMPOSE="deploy/compose/docker-compose.yml"

echo "── 交叉编译（内嵌控制台 + tools）"
# ⚠️ **可跳过重建**（BQ_DEPLOY_SKIP_BUILD=1，2026-11-12 实弹）：release-standalone 的
#   ldflags 里嵌了 BuildTime（`date -u`）⇒ **每次重建字节都不同** ⇒ 内容判等（sha256）
#   永远判「非同版」⇒ 116MB 每次全量重传（本链路只有几十 KB/s ⇒ 要几十分钟）。
#   ⇒ 需要「同一 commit 重发」时，跳过重建 + 内容判等才真能免传（产物必须就是该
#   commit 构建出来的——用前请核对 sha256）。
if [ "${BQ_DEPLOY_SKIP_BUILD:-0}" = "1" ]; then
  echo "  BQ_DEPLOY_SKIP_BUILD=1 ⇒ 沿用现有产物（不重建）"
  [ -x "$REL_BIN" ] || { echo "  ✗ 缺少产物 ${REL_BIN}" >&2; exit 1; }
  [ -x "$TOOLS_BIN" ] || { echo "  ✗ 缺少产物 ${TOOLS_BIN}" >&2; exit 1; }
else
  make release-standalone >/dev/null
  # ⚠️ tools 产物**存在不等于最新**（2026-11-12 实弹）：原判定「缺了才建」会把
  #   **陈旧**产物发上生产（tools/ 源码在批次 562 改过模块路径，而产物还是 11-07 的）。
  #   ⇒ 改成「产物比源码旧就重建」。
  if [ ! -x "$TOOLS_BIN" ] || [ -n "$(find tools -type f -newer "$TOOLS_BIN" -name '*.go' -print -quit 2>/dev/null)" ]; then
    echo "  tools 产物缺失或早于源码 ⇒ 重建"
    make -C tools cross >/dev/null
  fi
fi

# zentao-mini stdio 协议垫片（2026-11-20 实弹）：桥只实现 stateless MCP 2026-07-28
# （initialize 恒 -32601），而平台客户端只走 initialize 握手 ⇒ 不经垫片必失败。
# 产物随宿主 data/bin 走（容器 ./data:/app/data 挂载）而不烤进镜像：它是按 MCP
# 连接拉起的 stdio 子进程（4MB 小二进制），塞进镜像构建上下文不划算。
SHIM_BIN="${BQ_DEPLOY_SHIM_BIN:-bin/release/zentao-shim-linux-amd64}"
if [ "${BQ_DEPLOY_SKIP_BUILD:-0}" != "1" ] || [ ! -x "$SHIM_BIN" ]; then
  echo "  zentao-shim 产物重建"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$SHIM_BIN" ./cmd/zentao-shim
fi

# 装配面（纯函数，与门禁同源）：缺件即点名退出，不留 cryptic 的 cp 报错。
# shellcheck source=scripts/lib/deploy-context.sh
source "${ROOT}/scripts/lib/deploy-context.sh"

# ── 服务器侧：备份现役 ──
# 运行时定义（Dockerfile / compose）也进备份面：它们现在会被同步覆盖 ⇒ 回滚必须能还原。
echo "── 备份现役（*.bak-pre-${VER}）"
$SSH "cd $DIR && mkdir -p data/bin && for f in bianque-linux-amd64 bianque-tools-linux-amd64 Dockerfile docker-compose.yml data/bin/zentao-shim; do [ -f \$f ] && cp \$f \$f.bak-pre-${VER}; done"

# ⭐ 备份保留策略（2026-10-28 实弹）：发版每次留一份备份，**从不清理** ⇒ 215 堆积
# 498 份 / 9.1 GB（84 份 109 MB 二进制 + 25 份 Dockerfile），把根分区吃到 69%。
# 回滚价值只集中在最近几份 ⇒ 每族保留最新 N 份（缺省 3），其余清掉。
# 只清 `*.bak-pre-*` 这一族（发版备份）：DB/Redis/plugin 备份命名不同，不在此模式内，
# 不会被误删。
#
# ⭐ 按「族」分组而不是按文件：`for pat in *.bak-pre-*` 迭代到的是**文件名**（glob 已展开）
# ⇒ 逐文件判「同族份数」永远得 1 ⇒ 一份都不删（本地演练当场抓到的坑）。
# 正确形态：先取 `f%%.bak-pre-*` 的族前缀去重，再对每族按 mtime 排序保留前 N 份。
BAK_KEEP="${BQ_DEPLOY_BAK_KEEP:-3}"
echo "── 清理旧备份（每族保留最新 ${BAK_KEEP} 份）"
$SSH "cd $DIR && BAK_KEEP=$BAK_KEEP bash -s" <<'REMOTE_PRUNE'
set -uo pipefail
# ⚠️ 不在此处 cd：远端命令行已经 `cd $DIR`；`$DIR` 是**本地**变量，远端未定义
# （`set -u` 会直接报 unbound variable 退出——远端演练当场抓到的坑）。
for f in *.bak-pre-*; do
  [ -e "$f" ] || continue
  echo "${f%%.bak-pre-*}"
done | sort -u | while read -r base; do
  [ -n "$base" ] || continue
  n=$(ls -1d -- ${base}.bak-pre-* 2>/dev/null | wc -l)
  [ "$n" -gt "$BAK_KEEP" ] || continue
  ls -1dt -- ${base}.bak-pre-* 2>/dev/null | tail -n +$((BAK_KEEP + 1)) | while read -r p; do
    rm -rf -- "$p"
  done
  echo "  ${base}: 保留最新 ${BAK_KEEP} 份，清掉 $((n - BAK_KEEP)) 份"
done
REMOTE_PRUNE

# ── 同版判等（**内容**口径，2026-11-12 实弹）──
# 脚本每次都重建 ⇒ 二进制 mtime 必变 ⇒ rsync 的 quick check（size+mtime）永远判
# 「不同」⇒ 116MB 每次全量重传；而本链路实测只有几十 KB/s ⇒ 单次要几十分钟
# （脚本里早有「裸传 109MB 用了 37 分钟」的旧记录）。
# ⇒ 改成**内容判等**：远端 sha256 == 本地 sha256 ⇒ 跳过传输。
#    ⭐ 远端在**服务器本地**算哈希、只回传 32 字节 ⇒ 不占链路（关键：不能把整份
#    文件拉回本地算哈希，那比重传还慢）。
# ── 传输后**逐字节校验**（2026-11-12 实弹补）──
# ⚠️ rsync 退出码 0 **不等于**内容正确：openrsync 的 --partial 路径会产出「尺寸对、
#   内容错」的文件（见 rsync 调用处的注释）。⇒ 传输后必须核对 sha256，不符即中止
#   ——**绝不能**带着坏二进制去 compose build（那会把坏产物推到生产）。
# 判定点抽在 scripts/lib/deploy-transfer.sh（纯函数，与 check-deploy-gate.sh 同一入口）——
# 判定写在脚本主体里时，测试只能是文本匹配（自指、恒绿）；抽成纯函数后，门禁能直接
# 喂边界值并断言退出码（含「空哈希」这个最容易漏的边界）。
# shellcheck source=scripts/lib/deploy-transfer.sh
source "${ROOT}/scripts/lib/deploy-transfer.sh"

verify_transferred() {
  local local_file="$1" remote_file="$2"
  local lh rh
  lh="$(sha256sum "${local_file}" 2>/dev/null | cut -d' ' -f1)"
  rh="$($SSH "sha256sum ${remote_file} 2>/dev/null | cut -d' ' -f1" 2>/dev/null | tr -d '\r')"
  if ! deploy_transfer_verify_verdict "${lh}" "${rh}"; then
    echo "  ✗ 传输后校验不符（local=${lh:0:12}… remote=${rh:0:12}…）⇒ 中止发版（不带坏产物进生产）" >&2
    return 1
  fi
  echo "  传输后校验通过（sha256 一致）"
  return 0
}

same_version_skip() {
  local local_file="$1" remote_file="$2"
  local lh rh
  lh="$(sha256sum "${local_file}" 2>/dev/null | cut -d' ' -f1)"
  rh="$($SSH "sha256sum ${remote_file} 2>/dev/null | cut -d' ' -f1" 2>/dev/null | tr -d '\r')"
  if deploy_transfer_same_verdict "${lh}" "${rh}"; then
    echo "  同版跳过传输（sha256 一致）：${remote_file}"
    return 0
  fi
  echo "  非同版（local=${lh:0:12}… remote=${rh:0:12}…）⇒ 走传输"
  return 1
}

if [ "${MODE}" = "image" ]; then
  echo "── 拼装产物上下文 + buildx（${RUNTIME_DOCKERFILE}，tag: bianque:${VER}）"
  CTX="$(mktemp -d)"
  if ! deploy_context_assemble "$CTX" "$REL_BIN" "$TOOLS_BIN" "$CERT_BIN" "$ZONE_BIN"; then
    echo "❌ 产物上下文装配失败（缺件）——发版中止，未触碰服务器" >&2
    rm -rf "$CTX"
    exit 1
  fi
  # 基镜像版本**从 Dockerfile 派生**（不写死字面量）⇒ 候选表与运行时定义不可能分叉。
  BASE_VER="$(deploy_context_base_version "$RUNTIME_DOCKERFILE" 2>/dev/null || true)"
  if [ -z "$BASE_VER" ]; then
    echo "❌ 基镜像版本解析失败（${RUNTIME_DOCKERFILE} 里没有可识别的 alpine FROM）——发版中止" >&2
    rm -rf "$CTX"
    exit 1
  fi
  echo "  基镜像版本（来自运行时定义）：${BASE_VER}"

  # 基镜像缺失时的唯一可靠来源：**从 215 取同 tag 同 digest**。
  # 构建机镜像源不可达是常态（实测本机 docker.io 与 daocloud 均不可达）⇒ 靠本地拉取
  # 只能靠运气；而 215 有 registry mirrors ⇒ 它那份与构建机那份**必然同 digest**
  # （同一上游 tag、忠实代理）⇒ 这是「两条路径底座一致」的唯一可复现做法。
  seed_base_from_remote() {
    local base="$1"
    echo "  基镜像 ${base} 本地不存在：从 215 取（同 tag 同 digest）"
    if ! $SSH "docker save ${base}" 2>/dev/null | docker load >/dev/null 2>&1; then
      echo "  取基镜像失败：${base}" >&2
      return 1
    fi
    docker image inspect "$base" >/dev/null 2>&1 || {
      echo "  取回的基镜像里没有 ${base}（远端也没有该 tag？）" >&2
      return 1
    }
    return 0
  }

  # 基镜像候选逐个尝试（候选之间只有镜像源路径不同、版本相同）：本地有就直接用，
  # 没有就从 215 取，再不行换下一个候选。渲染到上下文目录，源文件零改动。
  BUILD_OK=0
  while IFS= read -r base; do
    if ! deploy_context_render_dockerfile "$RUNTIME_DOCKERFILE" "$CTX/Dockerfile" "$base"; then
      echo "  基镜像候选渲染失败：${base}"
      continue
    fi
    echo "  基镜像候选：${base}"
    if ! docker image inspect "$base" >/dev/null 2>&1; then
      seed_base_from_remote "$base" || { echo "  该基镜像不可用，换下一个候选"; continue; }
    fi
    if docker buildx build --platform linux/amd64 -t "bianque:${VER}" \
         -f "$CTX/Dockerfile" "$CTX" >/dev/null 2>&1; then
      BUILD_OK=1
      break
    fi
    echo "  该基镜像构建失败，换下一个候选"
  done <<EOF
$(deploy_context_base_candidates "$BASE_VER")
EOF
  rm -rf "$CTX"
  if [ "$BUILD_OK" != "1" ]; then
    echo "❌ 镜像构建失败（所有基镜像候选均不可用）——发版中止，未触碰服务器" >&2
    exit 1
  fi
  echo "── 镜像传输（save | load）并 retag 现役名"
  docker save "bianque:${VER}" | $SSH "docker load"
  drain_running
  $SSH "docker tag bianque:${VER} bianque:local && cd $DIR && docker compose up -d --no-build bianque"
else
  echo "── rsync 二进制 + 运行时定义 + compose build"
  # ⭐ 二进制传输开**线上压缩**（2026-10-29 实弹）：本机到 10.44 段走 tailnet DERP
  # 中继（hkg），实测裸传 109 MB 用了 **37 分钟**（≈50 KB/s）⇒ 发版窗口几乎全被
  # 传输吃掉。
  #
  # ⭐ 为什么用 `rsync -z` 而不是「先 gzip 再传」：gzip 方案每次都**全量**传 .gz
  # （约 35 MB），而 `rsync -z` 压的是**线上的 delta 流**——既压缩又保留 rsync 的
  # 原子替换语义（先写临时文件再改名）。
  # ⚠️ **更正（原注释说「二进制已同版时几乎不传」——实为假）**：rsync 的 quick check
  #   比的是 size + mtime，而脚本每次都重建 ⇒ mtime 必变 ⇒ **每次都全量重传**。
  #   「同版不传」这件事由上面的**内容判等（sha256）**真做，不是靠 rsync 的增量语义。
  # ⚠️ **不要用 --partial**（2026-11-12 实弹踩坑）：rsync 中断后留下**半截目标文件**，
  #   重试时 openrsync 会拿这份半截文件做 delta 重建（它假定目标与源等长、按块原地
  #   打补丁）⇒ 拼出来的文件**尺寸对但内容错**（实测 12169376 字节全对、sha256 不对）。
  #   ⇒ 宁可整块重传，也不用 --partial。
  # ⭐ -t（保时间戳）：让远端 mtime = 构建时刻（不是「传输时刻」）⇒ 远端文件的时间戳
  #   有意义（排查时能看出是哪个 build）。⚠️ 但它**不会**带来「同版免传」——ldflags 里
  #   嵌了 BuildTime ⇒ 每次重建字节都不同 ⇒ 免传靠上面的**内容判等（sha256）**。
  # ⭐ --timeout：默认 I/O 超时对本链路必然击穿（见 RSYNC_TIMEOUT 处注释）。
  same_version_skip "$REL_BIN" "${DIR}/bianque-linux-amd64" \
    || { rsync -z -t --timeout="${RSYNC_TIMEOUT}" "$REL_BIN" "$REMOTE:${DIR}/bianque-linux-amd64" && verify_transferred "$REL_BIN" "${DIR}/bianque-linux-amd64"; }
  same_version_skip "$TOOLS_BIN" "${DIR}/bianque-tools-linux-amd64" \
    || { rsync -z -t --timeout="${RSYNC_TIMEOUT}" "$TOOLS_BIN" "$REMOTE:${DIR}/bianque-tools-linux-amd64" && verify_transferred "$TOOLS_BIN" "${DIR}/bianque-tools-linux-amd64"; }
  # zentao-mini 协议垫片（2026-11-20）：宿主 data/bin 随 ./data:/app/data 进容器。
  $SSH "mkdir -p ${DIR}/data/bin"
  same_version_skip "$SHIM_BIN" "${DIR}/data/bin/zentao-shim" \
    || { rsync -z -t --timeout="${RSYNC_TIMEOUT}" "$SHIM_BIN" "$REMOTE:${DIR}/data/bin/zentao-shim" && verify_transferred "$SHIM_BIN" "${DIR}/data/bin/zentao-shim"; }
  # 运行时定义同步（批次三百八十七实弹修复）：215 上构建用的 Dockerfile 与 compose
  # 必须来自仓库 —— 否则仓库侧的基镜像钉版、healthcheck 探针（/readyz）、curl 依赖面
  # 对生产全是**空操作**（215 上曾是手工副本：compose 探针还指着 /health 深检）。
  rsync "$RUNTIME_DOCKERFILE" "$REMOTE:${DIR}/Dockerfile"
  rsync "$RUNTIME_COMPOSE" "$REMOTE:${DIR}/docker-compose.yml"
  drain_running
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

# ── 健康验证（真门禁，批次三百八十五）──
# 此前形态是「sleep 30 → 打印结果 → 无条件输出『部署完成』」：**判定结果从不参与
# 退出码**。2026-10-21 实弹：容器还在 "health: starting" 时 /health 已 503，脚本
# 照样打出「部署完成」⇒ 假绿（操作员以为验过了就离场，坏版本在线上跑）。
#
# 本版：先等容器 healthy（可配 BQ_DEPLOY_HEALTH_TIMEOUT，默认 180s），再由
# **判定面**（scripts/lib/deploy-gate.sh，与 check-deploy-gate.sh 同一入口）判定
# 容器状态 / /health 码 / /console 码 / 版本一致；任一不过 ⇒ 打印失败原因并
# **非零退出**。
HEALTH_TMO="${BQ_DEPLOY_HEALTH_TIMEOUT:-180}"

wait_healthy() {
  local waited=0 st
  while :; do
    st="$($SSH "docker inspect -f '{{.State.Health.Status}}' bianque-bianque-1 2>/dev/null" 2>/dev/null || echo unknown)"
    case "${st}" in
      healthy) return 0 ;;
      unhealthy) echo "  容器已 unhealthy（探针连续失败）" >&2; return 1 ;;
    esac
    if [ "${waited}" -ge "${HEALTH_TMO}" ]; then
      echo "  等待 healthy 超时（${HEALTH_TMO}s，现状=${st}）" >&2
      return 1
    fi
    echo "  等待容器 healthy…（${waited}s/${HEALTH_TMO}s，现状=${st}）"
    sleep 5
    waited=$((waited + 5))
  done
}

echo "── 健康验证（等容器 healthy，≤${HEALTH_TMO}s）"
GATE_OK=1
wait_healthy || GATE_OK=0

# 取样（判定在 lib 里）：/health 的「body + HTTP 码」用一次 curl 拿到。
hout="$($SSH "curl -s -m 8 -w '\n%{http_code}' http://127.0.0.1:8900/health" 2>/dev/null || true)"
hcode="$(printf '%s' "${hout}" | tail -n1)"
hbody="$(printf '%s' "${hout}" | sed '$d')"
ccode="$($SSH "curl -s -m 8 -o /dev/null -w '%{http_code}' http://127.0.0.1:8900/console" 2>/dev/null || echo 000)"
cstate="$($SSH "docker ps --filter name=bianque-bianque-1 --format '{{.Status}}'" 2>/dev/null || echo unknown)"
# 版本取 stdout 末行（stderr 有 sonic 的环境告警行，不参与比对）
gotver="$($SSH "docker exec bianque-bianque-1 /app/bianque -version 2>/dev/null" 2>/dev/null | tail -n1 | tr -d '\r' || true)"

# shellcheck source=scripts/lib/deploy-gate.sh
source "${ROOT}/scripts/lib/deploy-gate.sh"
if deploy_gate_verdict "${cstate}" "${hcode}" "${hbody}" "${ccode}" "${gotver}" "${VER}"; then
  echo "── 版本核对：${gotver}（期望 ${VER}）"
else
  GATE_OK=0
fi

if [ "${GATE_OK}" != "1" ]; then
  echo "❌ 部署健康闸未通过（版本 ${VER}，模式 ${MODE}）——已上线但未通过验证，勿据此认为发版成功" >&2
  echo "   排障：ssh ${REMOTE} 'cd ${DIR} && docker logs --tail 200 bianque-bianque-1'" >&2
  echo "   回滚：cd ${DIR} && for f in bianque-linux-amd64 bianque-tools-linux-amd64 Dockerfile docker-compose.yml; do [ -f \$f.bak-pre-${VER} ] && cp \$f.bak-pre-${VER} \$f; done && docker compose build bianque && docker compose up -d bianque" >&2
  exit 1
fi
echo "═══ 部署完成：${VER}（${MODE}）═══"
