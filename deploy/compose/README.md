# bianque docker compose 部署（Linux 内网 standalone 包）

应用与其配套（PostgreSQL 存储 + Redis + NATS 事件外发）单命令拉起，面向无法直连
Docker Hub 的内网主机（产物全部本机预构建，构建期零拉取；依赖镜像可用 `.env`
指向内网镜像源/本地已有镜像）。

## 1. 部署目录约定（/opt/bianque）

```
/opt/bianque/
├── docker-compose.yml        # 本目录拷贝
├── Dockerfile / .dockerignore
├── .env                      # 密钥（chmod 600，勿入库）
├── etc/config-prod.yaml      # 由 config-prod.yaml.example 渲染（注入真实密钥）
├── bianque-linux-amd64       # 主程序构建产物（构建上下文）
├── bianque-tools-linux-amd64 # MCP 工具构建产物（构建上下文；make tools-cross 产自仓内 tools/）
├── ca-certificates.crt       # HTTPS 根证书束（构建上下文）
├── zoneinfo.zip              # Go 时区库（构建上下文）
├── experts/                  # 领域包（挂载 ro）
├── knowledge/                # 本地知识库（挂载，飞轮可写）
└── data/                     # SQLite/凭证密钥落盘（自动创建；PG 模式仅存 credentials.key）
```

依赖镜像支持 `.env` 覆盖：`POSTGRES_IMAGE` / `REDIS_IMAGE` / `NATS_IMAGE`
（例：215 用本地已有 `postgres:18.4-alpine`，NATS 走
`docker.m.daocloud.io/library/nats:2.10-alpine`）。

**Milvus（可选，向量检索预留）**：compose 含 milvus standalone 三件套
（milvus + etcd + minio），挂 `profiles: ["milvus"]`——缺省 `up -d` 不拉起，
显式 `docker compose --profile milvus up -d` 启用。镜像可覆盖
`MILVUS_IMAGE` / `MILVUS_ETCD_IMAGE` / `MILVUS_MINIO_IMAGE`（内网同法指向
daocloud 源或本地已有）；gRPC 19530/metrics 9091 仅绑 127.0.0.1，应用侧
经容器网络走 `milvus:19530`。**应用侧尚未消费**（知识检索现走 TF-IDF
本地面，MilvusStore 为预留形态，bianque-pending 暂缓关账）——基础设施
先行，接线批次另启。

## 2. 构建产物（部署机执行）

```bash
# 主程序（内嵌 React 控制台；前置 pnpm）
make release-standalone                 # → bin/release/bianque-linux-amd64
# MCP 采集工具
make tools-cross                        # 仓内 tools/ → tools/dist/bianque-tools-linux-amd64（拷入构建上下文）
# 上下文附属物
cp /etc/ssl/cert.pem ca-certificates.crt          # macOS 用 /etc/ssl/cert.pem
cp "$(go env GOROOT)/lib/time/zoneinfo.zip" .
```

## 3. 组包与发放

```bash
# 3.1 渲染配置：占位符换真实密钥（示例以 env 变量方式生成，勿写进 shell 历史）
sed -e "s|<PLACEHOLDER_ALERT_TOKEN>|$(openssl rand -hex 24)|" \
    -e "s|<PLACEHOLDER_APPROVAL_SECRET>|$(openssl rand -hex 32)|" \
    -e "s|<PLACEHOLDER_JWT_SECRET>|$(openssl rand -hex 32)|" \
    deploy/compose/config-prod.yaml.example > <部署包>/etc/config-prod.yaml

# 安全批 2026-09-22 提示：反代前置时把反代地址写进 security.trusted_proxies，
# 否则 X-Forwarded-For 不被采信（匿名 IP 配额将按反代出口 IP 记账）。

# 3.2 .env：cp deploy/compose/.env.example <部署包>/.env 后填 OPENAI_API_KEY /
#     BQ_CREDENTIAL_KEY（openssl rand -hex 32）/ 镜像覆盖项，chmod 600

# 3.3 rsync 到目标机并拉起
rsync -az --delete <部署包>/ 215:/opt/bianque/
ssh 215 'cd /opt/bianque && docker compose up -d --build'
```

## 4. 验收

- `curl http://<host>:8900/health` → `{"status":"ok"}`（MCP server 拉起约需 6s+）
- 控制台 `http://<host>:8900/console`；指标 `:8900/metrics`
- `docker compose ps` 四服务 healthy/running；`docker compose logs bianque | grep -i error`
- knowledge-base/datasources 首次部署在 health 里报「未配置」属预期（未接 RAGFlow/数据源实例）

## 5. 与 systemd standalone 形态的关系

二进制与配置同 DEPLOY.md 的 `/opt/bianque` 约定，仅进程管理从 systemd 换成
compose（cluster 存储形态：PG + Redis + NATS）。存储在 config 里由
`storage.mode: sqlite|postgres` 切换；单机小规模用 SQLite 时可把 compose 里
postgres/redis 服务删掉、配置改回 standalone。

## TDAI 记忆栈（tdai-memory.yml，批次一百三十六）

TencentDB-Agent-Memory 三容器（memory-core 8420 / memory-hub 8125+8424 / memory-proxy
8096）拼装段，`--profile memory` 缺省不拉起；应用侧零接线。推荐消费路径=①proxy 零代码
试点（主诊断链 deep 档案 base_url 指 `http://memory-proxy:8096/proxy/<space>`，开闸前
必须实测记忆注入对诊断链 JSON 嵌出/思维流的影响）；②/v3/tools 包装为 MCP 专家工具
（二期）。镜像版本钉定与 daocloud 可达性待实测（文件头注）；生命周期三坑见文件头注。
