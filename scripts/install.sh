#!/usr/bin/env bash
# install.sh — bianque 一键安装组包（start.sh 式配方，M6）。
#
# 定位：把「从源码到可部署安装包」收敛成一条命令。产物是一个自包含目录
# （+ 同名 tar.gz）：二进制、工具面、compose 运行时、配置模板、证书束/时区库齐全，
# 目标机无需 Go 工具链，包内一条 `./bianque-linux-amd64 tool deploy --dir .` 即可拉起。
#
# 用法：
#   scripts/install.sh                        # 构建 + 组包 → dist/bianque-bundle/
#   scripts/install.sh --arch arm64           # 指定目标架构（缺省=本机架构）
#   scripts/install.sh --skip-build           # 复用 bin/release + tools/dist 既有产物
#   scripts/install.sh --start                # 组包后**本机立即拉起**（需 docker compose）
#   scripts/install.sh --out /tmp/bq-bundle   # 自定义输出目录
#
# 判据（与 README「验收不过就算失败」同纪律）：
#   - 缺任一构建产物 / compose 物料 ⇒ 组包失败（不产出半包）
#   - 证书束或 zoneinfo.zip 取不到 ⇒ 失败并给出取得路径（缺了它们镜像能起但
#     HTTPS/时区行为错——这类故障到运行期才显形，必须在组包期拦下）
#   - --start 时探活不过 ⇒ 整条命令失败（由 `tool deploy` 的验收语义保证）
#
# 与既有路径的关系：
#   - 内网 standalone 部署（215/43）= 本脚本产物 + deploy-215.sh/deploy-43.sh 的镜像路径；
#     那两个脚本管「发版」，本脚本管「首次安装包」。
#   - `bianque tool deploy` 管「目标机上渲染配置→生成密钥→拉起→验收」；本脚本不重复它，
#     只负责把它的输入（部署目录）拼齐。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

OUT="dist/bianque-bundle"
ARCH="auto"
DO_BUILD=1
DO_START=0

log() { printf '%s\n' "── $*"; }
die() { printf '%s\n' "✗ $*" >&2; exit 1; }

usage() {
  sed -n '2,26p' "$0" | sed 's/^# \{0,1\}//'
  exit 0
}

while [ $# -gt 0 ]; do
  case "$1" in
    --out) OUT="${2:?--out 需要目录参数}"; shift 2 ;;
    --arch) ARCH="${2:?--arch 需要 amd64|arm64}"; shift 2 ;;
    --skip-build) DO_BUILD=0; shift ;;
    --start) DO_START=1; shift ;;
    -h|--help) usage ;;
    *) die "未知参数 $1（--help 看用法）" ;;
  esac
done

# ── 架构归一（uname -m → Go GOARCH）──
if [ "${ARCH}" = "auto" ]; then
  case "$(uname -m)" in
    x86_64|amd64) ARCH="amd64" ;;
    arm64|aarch64) ARCH="arm64" ;;
    *) die "无法识别本机架构 $(uname -m)；用 --arch amd64|arm64 显式指定" ;;
  esac
fi
case "${ARCH}" in amd64|arm64) ;; *) die "--arch 只支持 amd64|arm64（收到 ${ARCH}）" ;; esac

# ── 1. 构建（release-standalone 双架构 + tools cross）──
if [ "${DO_BUILD}" = "1" ]; then
  log "构建主程序（make release-standalone，双架构内嵌控制台）"
  make release-standalone
  log "构建 MCP 工具面（make tools-cross）"
  make tools-cross
else
  log "跳过构建（--skip-build）：复用 bin/release + tools/dist 产物"
fi

MAIN_BIN="bin/release/bianque-linux-${ARCH}"
TOOLS_BIN="tools/dist/bianque-tools-linux-${ARCH}"
[ -f "${MAIN_BIN}" ] || die "缺主程序产物 ${MAIN_BIN}（去掉 --skip-build 重跑）"
[ -f "${TOOLS_BIN}" ] || die "缺工具面产物 ${TOOLS_BIN}（去掉 --skip-build 重跑）"

# ── 2. 证书束（macOS/Linux 两形态）──
CA_SRC=""
for p in /etc/ssl/cert.pem /etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt; do
  if [ -f "$p" ]; then CA_SRC="$p"; break; fi
done
[ -n "${CA_SRC}" ] || die "找不到系统根证书束（试过 /etc/ssl/cert.pem、/etc/ssl/certs/ca-certificates.crt、/etc/pki/tls/certs/ca-bundle.crt）"
log "证书束：${CA_SRC}"

# ── 3. zoneinfo.zip（Go 时区库；alpine 无 tzdata，缺它 cron/日志恒 UTC）──
ZI_SRC=""
if command -v go >/dev/null 2>&1; then
  ZI_SRC="$(go env GOROOT)/lib/time/zoneinfo.zip"
fi
if [ ! -f "${ZI_SRC:-/nonexistent}" ]; then
  for p in /usr/local/go/lib/time/zoneinfo.zip /usr/lib/go/lib/time/zoneinfo.zip /opt/homebrew/lib/go/lib/time/zoneinfo.zip; do
    if [ -f "$p" ]; then ZI_SRC="$p"; break; fi
  done
fi
[ -f "${ZI_SRC:-/nonexistent}" ] || die "找不到 zoneinfo.zip（随 Go 发行：\$(go env GOROOT)/lib/time/zoneinfo.zip；缺它时区全变 UTC）"
log "时区库：${ZI_SRC}"

# ── 4. 组包（先写临时目录，全部齐了再换名——不产出半包）──
TMP="${OUT}.tmp"
rm -rf "${TMP}"
mkdir -p "${TMP}/etc" "${TMP}/experts" "${TMP}/knowledge" "${TMP}/data"

# ⚠ 文件名归一：运行时 Dockerfile 的 COPY 路径是固定的（bianque-linux-amd64 /
# bianque-tools-linux-amd64）。arm64 产物也按这两个名字落包——**这个后缀是
# 镜像内的路径名，不是产物的目标架构**（43 装台改名配方同源，见 deploy-43.sh 头注）。
# 架构由二进制自身决定，docker build 与运行时不需要知道它叫什么。
cp "${MAIN_BIN}" "${TMP}/bianque-linux-amd64"
cp "${TOOLS_BIN}" "${TMP}/bianque-tools-linux-amd64"
chmod +x "${TMP}/bianque-linux-amd64" "${TMP}/bianque-tools-linux-amd64"
cp "${CA_SRC}" "${TMP}/ca-certificates.crt"
cp "${ZI_SRC}" "${TMP}/zoneinfo.zip"

for f in docker-compose.yml Dockerfile .dockerignore config-prod.yaml.example .env.example; do
  [ -f "deploy/compose/${f}" ] || die "缺 compose 物料 deploy/compose/${f}"
  cp "deploy/compose/${f}" "${TMP}/${f}"
done

# 产物指纹（目标机可复核「装的是哪一版」）
(cd "${TMP}" && shasum -a 256 bianque-linux-amd64 bianque-tools-linux-amd64 > sha256sums.txt)

rm -rf "${OUT}"
mv "${TMP}" "${OUT}"

# 目录包 + tar.gz 双形态（传目标机用 tar.gz 最省心，本地 --start 用目录）
TARBALL="${OUT}.tar.gz"
rm -f "${TARBALL}"
tar -czf "${TARBALL}" -C "$(dirname "${OUT}")" "$(basename "${OUT}")"

log "安装包就绪：${OUT}/（$(du -sh "${OUT}" | cut -f1)）与 ${TARBALL}（$(du -sh "${TARBALL}" | cut -f1)）"
log "目标机安装（包内一条命令，渲染配置→生成密钥→拉起→探活验收）："
printf '    tar -xzf %s && cd %s\n' "$(basename "${TARBALL}")" "$(basename "${OUT}")"
printf '    ./bianque-linux-amd64 tool deploy --dir . \\\n'
printf '        --template ./config-prod.yaml.example --env-template ./.env.example\n'

# ── 5. 可选：本机立即拉起（需 docker compose；探活不过整条失败）──
if [ "${DO_START}" = "1" ]; then
  log "本机拉起（--start）：bianque tool deploy --dir ${OUT}"
  "${OUT}/bianque-linux-amd64" tool deploy --dir "${OUT}" \
    --template "${OUT}/config-prod.yaml.example" \
    --env-template "${OUT}/.env.example"
fi