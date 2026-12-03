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

### 3.0 组包一条命令（源码机）

`scripts/install.sh`（≡ `make bundle`）把第 2 节的构建与上下文附属物收敛成一条命令，
产出 `dist/bianque-bundle/` 目录 + 同名 `tar.gz`（二进制、工具面、compose 运行时、
配置模板、证书束、时区库、`experts/ knowledge/ data/` 骨架、sha256 清单齐全）：

```bash
scripts/install.sh                 # 缺省=本机架构；--arch arm64 交叉指定
scripts/install.sh --skip-build    # 复用 bin/release + tools/dist 既有产物
scripts/install.sh --start         # 组包后本机立即拉起（需 docker compose，探活不过即失败）
```

### 3.1 目标机一条命令（推荐）

`bianque tool deploy` 把下面 3.2~3.4 的全部步骤收敛成一条命令，且**验收不过就算失败**：

```bash
# 部署到目标机（需已把 compose/Dockerfile/二进制等构建上下文拷入该目录）
bianque tool deploy --dir /opt/bianque
```

它做四件事，每件都是「错了会立刻发现」而不是「跑下去才知道」：

1. **渲染配置**：把 `config-prod.yaml.example` 里的 `<PLACEHOLDER_*>` 全部替换成真实值。
   **漏一个占位符即报错**——漏填的失效形态是「服务能起、行为不对」
   （比如审批凭据 HMAC 密钥是空串），这类故障要到第一次真实审批才炸。
2. **生成密钥**：本机 CSPRNG 生成（审批 HMAC 32B / JWT 32B / webhook token 24B /
   凭证主密钥 32B），直接写入 0600 权限的 `.env`——**不经 shell、不进 shell 历史**。
3. **拉起**：`docker compose up -d --build`。
4. **验收**：真探活 `/health`（深检）+ `/readyz`（就绪）+ `/metrics`（可观测性出口），
   轮询到就绪为止；**探活不过则整条命令失败**。

幂等：重复执行**不轮换密钥、不覆盖既有配置**（除非 `--rotate-secrets`），
故可以挂进 CI 或运维巡检反复跑。已有 `.env` 的密钥会被复用——
轮换凭证主密钥会让已存凭证全部无法解密。

常用参数：

```bash
bianque tool deploy --dry-run                  # 预检：只渲染不落盘不启动
bianque tool deploy --check-only                # 只对已部署实例做健康验收
bianque tool deploy --rotate-secrets            # 显式轮换密钥
bianque tool deploy --secret KEY=VALUE          # 用外部密钥（如客户 KMS 产出）替代本地生成
BQ_DEPLOY_SECRETS="A=1,B=2" bianque tool deploy # 同上，走环境变量（不进 shell 历史）
```

**密钥值不会被打印到终端**（值一进终端就进日志与历史），只报「已生成 N 个密钥，
见 .env」。

### 3.2 手工路径（无 Go 工具链时）

```bash
# 3.2 渲染配置：占位符换真实密钥（示例以 env 变量方式生成，勿写进 shell 历史）
sed -e "s|<PLACEHOLDER_ALERT_TOKEN>|$(openssl rand -hex 24)|" \
    -e "s|<PLACEHOLDER_APPROVAL_SECRET>|$(openssl rand -hex 32)|" \
    -e "s|<PLACEHOLDER_JWT_SECRET>|$(openssl rand -hex 32)|" \
    deploy/compose/config-prod.yaml.example > <部署包>/etc/config-prod.yaml

# 安全批 2026-09-22 提示：反代前置时把反代地址写进 security.trusted_proxies，
# 否则 X-Forwarded-For 不被采信（匿名 IP 配额将按反代出口 IP 记账）。

# 3.3 .env：cp deploy/compose/.env.example <部署包>/.env 后填 OPENAI_API_KEY /
#     BQ_CREDENTIAL_KEY（openssl rand -hex 32）/ 镜像覆盖项，chmod 600

# 3.4 rsync 到目标机并拉起
rsync -az --delete <部署包>/ 215:/opt/bianque/
ssh 215 'cd /opt/bianque && docker compose up -d --build'
```

## 4. 验收

- `curl http://<host>:8900/health` → **ekit 统一信封**（MCP server 拉起约需 6s+）：
  `{"code":0,"data":{"status":"ok","checks":[{"name":"db","status":"ok"}]},"message":"success","trace_id":"..."}`。
  **判据是 `data.status`**（`ok` / `degraded` / `error`），不是顶层——顶层只有
  `code`/`message`；逐项结果在 `data.checks` **数组**里，详情在单项的 `error` 字段。
  裸 `{"status":"ok"}` 是 `/healthz`（存活）与 `/readyz`（就绪）的形态。
- 控制台 `http://<host>:8900/console`；指标 `:8900/metrics`
- `docker compose ps` 四服务 healthy/running；`docker compose logs bianque | grep -i error`
- knowledge-base/datasources 首次部署在 health 里报「未配置」属预期（未接 RAGFlow/数据源实例）

一条命令做同样的事（**探活不过即失败**）：

```bash
bianque tool deploy --dir /opt/bianque --check-only
```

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

## 观测面 overlay（obs/，批次五百九十三）

观测栈（Langfuse + OTel Collector + Jaeger）与指标面（Prometheus + Grafana）**不在
主 compose 里**——主 compose `up -d` 零观测容器，需要时显式叠加：

```bash
# 观测面（复用主 compose 的 postgres，库 langfuse）
scripts/deploy-obs.sh --dir /opt/bianque
# 指标面
scripts/deploy-obs.sh --dir /opt/bianque --metrics
# 只验收
scripts/deploy-obs.sh --dir /opt/bianque --check
```

手工等价形态（不跑脚本时）：

```bash
docker compose -f docker-compose.yml -f obs/docker-compose.obs.yml up -d
docker compose -f docker-compose.yml -f obs/docker-compose.obs.yml -f obs/docker-compose.metrics.yml up -d
```

要点：

- **overlay 必须与主文件叠加**（`--project-directory` 取部署根）——`obs/` 里的
  `./obs/...` 相对路径按项目目录解析；
- 复用主 compose 的 postgres（库 `langfuse`，`deploy-obs.sh` 自动建）；不建库时
  langfuse-web 迁移失败、health 一直不过；
- 每容器带 `deploy.resources.limits`（观测面可以慢，不能把宿主拖进 swap）；
- 镜像现实：**官方 `minio/minio` 已从 Docker Hub 下架**，用 `pgsty/minio`（可覆盖
  `MINIO_IMAGE`）；Jaeger tag 形如 `1.76.0`（`1.72` 不存在）；
- 应用侧接线（`etc/config-prod.yaml`）：`otel.enable: true` + `endpoint: otel-collector:4317`；
  想把 prompt/completion 正文写进 trace 才开 `otel.capture_content: true`（缺省关，
  开启时已脱敏+截断）；
- 访问面 / 故障速查 / 拆除见 `docs/OBSERVABILITY_RUNBOOK.md`。
