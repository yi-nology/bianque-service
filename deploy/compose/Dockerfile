# bianque 运行时镜像：免 CGO 静态二进制 + 采集/执行 MCP 工具，基础镜像仅需 alpine（内网可离线构建）。
#
# ⚠️ **本文件是运行时定义的唯一来源**（批次三百八十七实弹）：
#   rsync 路径（215 上 compose build）与 `--image` 路径（本地 buildx 构建后 save|load）
#   **共用这一份** ⇒ 换发版方式不再等于换运行时。
#
# 此前两份定义（deploy/compose/Dockerfile + deploy/compose/Dockerfile.runtime）内容漂移，
# 且基镜像一浮（alpine:latest）一钉（3.20）⇒ 实测两条路径的 userland 差 4 个 minor
# （alpine 3.24.2 / curl 8.22.0 vs alpine 3.20 / curl 8.14.1）⇒ 「换发版方式 = 换运行时」。
# 现在：一份文件、一个钉版基镜像 ⇒ 两条路径逐字节同源。
#
# 构建上下文需先放入：
#   bianque-linux-amd64        主程序（make release-standalone 产物，内嵌控制台）
#   bianque-tools-linux-amd64  MCP 工具（lacus/bianque-tools 仓库 make cross 产物）
#   ca-certificates.crt        HTTPS 根证书束（macOS: /etc/ssl/cert.pem；Linux: /etc/ssl/certs/ca-certificates.crt）
#   zoneinfo.zip               Go 时区库（$(go env GOROOT)/lib/time/zoneinfo.zip；alpine 无 tzdata）
#
# 基镜像**钉死小版本**（alpine:3.24.2），不写 latest：
#   浮动 tag ⇒ 同一份代码在不同时间部署得到不同 userland（不可复现，且「发出去的不是本次
#   要发的东西」）。实测 215 当时的 alpine:latest 解析到 3.24.2（digest 294b683cb724），
#   与钉版同 digest ⇒ 钉版化对现役是**零运行时变化**，只消灭漂移。
#
# 缺基镜像时（构建机镜像源不可达）由 deploy-215.sh 从 215 取同 tag 同一 digest
# （`ssh … docker save <base> | docker load`）⇒ 两条路径的基镜像逐字节一致。
FROM alpine:3.24.2

# 基镜像指纹（两条路径同值）：构建时写进镜像元数据 ⇒ 运行时可查「这个容器跑在什么底座上」
# （docker inspect 的 LABEL / docker history 的 ADD 层），不必靠猜。
LABEL bq.runtime.base="alpine:3.24.2"

# curl：ask-ops 只读采集面（领域包技能 curl GET 健康端点/API，如 gitlab-ops）的运行时
# 依赖——alpine 缺省只有 busybox wget，技能处方统一按 curl 形态（批次二百零六实弹：
# om-gitlab 远程实例诊断撞 curl: not found）。
# git：插件市场 browse/install/upgrade 的服务端取件面（批599 静态核查：此前运行级
# 无 git，容器内市场端点恒撞 clone 失败；本地路径 hub 模式不受影响）。
# python3：script_validate 平台工具执行 validate.py 的运行时依赖（批613 43 实弹：
# 缺它时工具报 exec: "python3": executable file not found in $PATH，script-assistant 整步失败）。
RUN apk add --no-cache curl git python3

COPY bianque-linux-amd64 /app/bianque
COPY bianque-tools-linux-amd64 /app/bin/bianque-tools
COPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY zoneinfo.zip /app/zoneinfo.zip
RUN chmod +x /app/bianque /app/bin/bianque-tools

WORKDIR /app
ENV ZONEINFO=/app/zoneinfo.zip TZ=Asia/Shanghai
EXPOSE 8900

# 健康检查自足：alpine 有内置 wget（busybox），compose healthcheck 与本声明二选一即可。
#
# 用 /readyz 而**不是** /health（与 compose healthcheck、k8s readinessProbe 对齐）：
# /health 是**深检**（含 MCP 工具面自检 + url server 探活），依赖挂了它就 503
# ——拿它当自动探针等于「把依赖故障放大成平台故障」。/health 深检留给人工诊断面
# （curl :8900/health）。
HEALTHCHECK --interval=30s --timeout=5s --start-period=40s --retries=5 \
  CMD wget -qO- http://127.0.0.1:8900/readyz || exit 1
ENTRYPOINT ["./bianque"]
CMD ["-env", "prod"]
