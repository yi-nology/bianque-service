#!/usr/bin/env bash
# sync-215.sh — 导航页三件套同步上 215 并 reload openresty（批次三百三十六）。
#
# 用法：deploy/nav/sync-215.sh
# 内容：index.html → 站点 index/ ；00-nav-root.conf → 站点 proxy/00-nav.conf ；
#       jaeger.kylin.me.conf → conf.d/ 。nginx -t 不过则不动现役、不 reload。
#
# 回滚（两条 ssh 命令，无需本脚本）：
#   ssh root@10.44.129.215 "rm /opt/1panel/www/sites/bianque.kylin.me/proxy/00-nav.conf \
#     /opt/1panel/www/conf.d/jaeger.kylin.me.conf"
#   docker exec <openresty容器> nginx -s reload   # 根路径即回到扁鹊 app 401 原状
#
# 注：macOS bash 3.2——变量后紧跟中文一律 ${VAR} 花括号形态（AGENTS.md 多字节炸弹）。
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REMOTE="${BQ_DEPLOY_REMOTE:-root@10.44.129.215}"
SSH="ssh -o ProxyJump=none -o ConnectTimeout=15 ${REMOTE}"
SITE="/opt/1panel/www/sites/bianque.kylin.me"
CONFD="/opt/1panel/www/conf.d"

echo "── 同步导航页三件套 → ${REMOTE}"
${SSH} "[ -f ${SITE}/index/index.html ] && cp ${SITE}/index/index.html ${SITE}/index/index.html.bak || true"
scp -o ProxyJump=none "${HERE}/index.html"          "${REMOTE}:${SITE}/index/index.html"
scp -o ProxyJump=none "${HERE}/00-nav-root.conf"    "${REMOTE}:${SITE}/proxy/00-nav.conf"
scp -o ProxyJump=none "${HERE}/jaeger.kylin.me.conf" "${REMOTE}:${CONFD}/jaeger.kylin.me.conf"

echo "── openresty 配置校验 + reload"
C="$(${SSH} "docker ps --format '{{.Names}}' | grep -i openresty | head -1")"
[ -n "${C}" ] || { echo "FATAL: 未找到 openresty 容器"; exit 1; }
${SSH} "docker exec ${C} nginx -t" || { echo "FATAL: nginx -t 不过，现役未动（新文件已落盘但不生效）"; exit 1; }
${SSH} "docker exec ${C} nginx -s reload"

echo "── 验证"
${SSH} "curl -sk --resolve bianque.kylin.me:443:127.0.0.1 https://bianque.kylin.me/ | grep -o '<title>[^<]*' | head -1"
${SSH} "curl -sk --resolve bianque.kylin.me:443:127.0.0.1 -o /dev/null -w 'console -> %{http_code}\n' https://bianque.kylin.me/console"
${SSH} "curl -s --resolve jaeger.kylin.me:80:127.0.0.1 -o /dev/null -w 'jaeger  -> %{http_code}\n' http://jaeger.kylin.me/"
echo "── 完成：https://bianque.kylin.me/ （根路径=导航页）"
