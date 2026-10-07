# bianque 运行时镜像：免 CGO 静态二进制 + 采集/执行 MCP 工具，基础镜像仅需 alpine（内网可离线构建）。
# 构建上下文需先放入：
#   bianque-linux-amd64        主程序（make release-standalone 产物，内嵌控制台）
#   bianque-tools-linux-amd64  MCP 工具（lacus/bianque-tools 仓库 make cross 产物）
#   ca-certificates.crt        HTTPS 根证书束（macOS: /etc/ssl/cert.pem；Linux: /etc/ssl/certs/ca-certificates.crt）
#   zoneinfo.zip               Go 时区库（$(go env GOROOT)/lib/time/zoneinfo.zip；alpine 无 tzdata）
FROM alpine:latest

# curl：ask-ops 只读采集面（领域包技能 curl GET 健康端点/API，如 gitlab-ops）的运行时
# 依赖——alpine 缺省只有 busybox wget，技能处方统一按 curl 形态（批次二百零六实弹：
# om-gitlab 远程实例诊断撞 curl: not found）。
RUN apk add --no-cache curl

COPY bianque-linux-amd64 /app/bianque
COPY bianque-tools-linux-amd64 /app/bin/bianque-tools
COPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY zoneinfo.zip /app/zoneinfo.zip
RUN chmod +x /app/bianque /app/bin/bianque-tools

WORKDIR /app
ENV ZONEINFO=/app/zoneinfo.zip TZ=Asia/Shanghai
ENTRYPOINT ["./bianque"]
CMD ["-env", "prod"]
