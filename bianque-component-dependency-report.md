# 扁鹊（bianque）组件依赖清单

> 用途：技术汇报 / 部署评审
> 口径：全部条目**已核对到代码装配点**（配置键 → 装配函数 → 编排文件），不采信文档描述
> 生成时间：2026-10-26

---

## 0. 一句话总览

扁鹊是**单体 Go 服务 + 11 个 MCP 工具子进程 + 单页控制台**。它自身没有强绑定的外部中间件：
最小形态（standalone）**只需一个 SQLite 文件 + 一个 OpenAI 兼容 LLM 端点**即可跑起来；
所有重型组件（PostgreSQL / Redis / NATS / Milvus / Langfuse / ClickHouse / MinIO / Jaeger）
都是**按形态与场景逐层叠加**的可选件。

> 这句话是汇报的核心：**依赖是「可分层装配」的，不是「一整套中间件全家桶」。**

---

## 1. 部署形态决定依赖强度

`mode` 字段是总开关（`internal/conf/config.go`）：

| 形态 | mode | 存储 | 必需外部组件 | 典型场景 |
|---|---|---|---|---|
| **单机** | `standalone` | SQLite（内嵌） | **仅 LLM 端点** | 开发、演示、单机试点 |
| **集群** | `cluster` | PostgreSQL | PG + Redis + LLM | 生产多副本 |
| 观测旁路 | 叠加 `otel.*` | — | OTel Collector → Langfuse / Jaeger | 生产可观测 |
| 向量检索 | 叠加 `rag.backend: milvus` | — | Milvus + Embedding 服务 | 语义检索 / 意图语义路由 |

---

## 2. 运行时基础设施（数据层）

### 2.1 PostgreSQL — 集群形态主存储 【cluster 硬依赖】

| 项 | 值 |
|---|---|
| 作用 | 会话 / 事件 / 凭据 / 审计链 / 知识台账等全部业务数据 |
| 配置键 | `storage.mode: postgres` + `storage.postgres.dsn` |
| 连接池 | `storage.pool.max_open_conns`（缺省 10，显式 0 拒载=不限）· `max_idle_conns`（缺省 5）· `conn_max_lifetime`（缺省 30m） |
| 镜像 | `postgres:16-alpine`（默认）；内网 215 用 `.env` 覆盖为 `postgres:18.4-alpine` |
| 容量预算 | **副本数 × max_open_conns ≤ PG max_connections × 80%**（剩余 20% 留给运维/备份/迁移） |

> ⚠️ 上线首日最可能的事故点：database/sql 缺省不限连接，副本一多就打满 PG `max_connections=100`
> ⇒ 全站 `too many clients`。**平台侧已给有界缺省并拒绝显式 0，但副本数多时必须按预算显式分摊。**

### 2.2 Redis — 自动化定时任务跨副本预约 【cluster 硬依赖】

| 项 | 值 |
|---|---|
| 作用 | `timertask` 的 Redis 后端 —— 定时任务在多副本间不重复触发 |
| 配置键 | `redis.addr` |
| 镜像 | `redis:7-alpine`，`--appendonly yes` |
| 注意 | 与观测面 Langfuse 的 Redis 是**两套独立实例**（后者带 `requirepass`） |

### 2.3 NATS — 事件外发旁路 【可选，缺省零开销】

| 项 | 值 |
|---|---|
| 作用 | 平台事件对外广播（下游旁路消费） |
| 配置键 | `nats.url`（未配置 = 零开销零行为） |
| 镜像 | `nats:2-alpine`，`-js` 开启 JetStream |
| 部署提示 | 不部署时 compose 里的 `nats` 段**可整段删除** |

### 2.4 SQLite — 单机形态内嵌存储 【standalone 硬依赖】

| 项 | 值 |
|---|---|
| 实现 | `github.com/glebarez/sqlite`（纯 Go，**无 CGO**） |
| 配置键 | `storage.mode: sqlite` + `storage.sqlite.path` |
| 自动 pragma | WAL + `busy_timeout=5000` + `foreign_keys=ON`（`repo.Open` 注入） |

### 2.5 Milvus — 向量库 【可选】

| 项 | 值 |
|---|---|
| 作用 | 知识库向量索引 + 意图语义路由的向量来源 |
| 配置键 | `rag.backend: milvus` + `rag.milvus.address`（`127.0.0.1:19530`）+ `rag.milvus.collection`（缺省 `agentkit_knowledge`） |
| 镜像 | `milvusdb/milvus:v2.4.15`，**standalone 单容器 + embedded etcd + local storage**（免 etcd/minio 两镜，内网镜像源白名单友好） |
| 启动 | `docker compose --profile milvus up -d`（**缺省不拉起**） |
| 降级 | 配置不全或连接失败 **自动回退 local（TF-IDF）**，启动日志告警 —— 检索面永不因向量面缺失而禁用 |

### 2.6 外部可观测数据源（datasources）【可选】

六类**只读**查询源，经 YAML 声明（路径 `BQ_DATASOURCES_CONFIG`）：

| 数据源 | 说明 |
|---|---|
| Prometheus | 指标查询 |
| Alertmanager | 告警查询 |
| 夜莺 Nightingale | 国产监控 |
| Loki | 日志 |
| Elasticsearch | 检索（走 URI search，不收 body） |
| n8n | 工作流 |

- 零实例时**工具如实报「未配置」，server 正常起**（挂载即治理，配没配数据是实例的事）
- 出站走 `egress.PrivateNoLoopback` 守卫：私网放行（自建监控面在内网，本就是本能力目的）、**回环拒**（防平台沦为出网代理的 P1 安全洞）、云元数据 `169.254.169.254` 恒拒

### 2.7 RAGFlow — 外部知识库检索后端 【可选】

- 工具面：`knowledge-base`（`tools/servers/kbx`），提供 `retrieve` / `health` 两工具
- 环境变量：`KB_BASE_URL` + `KB_API_KEY`
- 无 key 时 health 如实报未配置（不报错、不阻塞启动）

---

## 3. 模型面

### 3.1 LLM（OpenAI 兼容 chat）【★ 唯一无条件硬依赖】

| 项 | 值 |
|---|---|
| 作用 | 编排引擎每个环节都要调用 —— 意图识别 / 专家派发 / 工具选择 / 结论生成 |
| 配置键 | `llm.base_url` · `llm.api_key_env` · `llm.model` · `llm.strong_model` · `llm.fallback_model` · `llm.call_concurrency` · `llm.pricing` |
| 现役端点 | 阿里百炼 token plan：`https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1` |
| 现役模型 | `deepseek-v4.1-flash`（快链与强档同模型；分档时改 `strong_model`） |
| 密钥 | 环境变量 `OPENAI_API_KEY`（`sk-sp-` 前缀） |
| 稳定性 | 调用并发自护（`call_concurrency: 3`，阿里限流突发 429 实证）+ 主模型熔断器（配了 fallback 才生效） |

> **任何形态都离不开 LLM 端点** —— 这是唯一没有降级路径的依赖。

### 3.2 Embedding 服务（OpenAI 兼容 `/v1/embeddings`）【条件启用】

| 项 | 值 |
|---|---|
| 作用 | Milvus 向量索引 + 意图语义路由层的向量来源 |
| 配置键 | `rag.embedding.base_url` / `api_key_env` / `model` / `dim` |
| 候选端点 | 硅基流动 bge-m3 · 阿里 dashscope text-embedding-v3 · 自建 TEI |
| 启用路径 | ① 换真 embedding 端点 → ② `routecheck -semantic -env local` 校准阈值 → ③ 开 `intent.semantic.enabled` |

> ⚠️ **「配置齐即激活」是本仓历史实弹事故点**：`rag.embedding` 段存在即激活意图语义层，
> 调试假服务（所有向量近似常量）会让语义层乱接管 golden 路由 —— 实弹 23 条断言红。
> 现已显式关闸，且「`rag.embedding` 段双主人」（同时喂 RAG 索引与意图语义）在 schema 注释互指。

### 3.3 决策模型 —— System One 协议 【可选，缺省 off】

> **先澄清一个容易汇报错的概念**：
> **System One 是「协议名」不是「某个服务」**。它有两个同协议同载荷的实现：

| 实现 | 形态 | 依赖 |
|---|---|---|
| **Jev** | TypeSafe 托管 | 需 `BQ_DECISION_API_KEY` |
| **Laya** | **自托管**，Apache-2.0，`pip install "laya[serve]"` | 需自己部署端点 |

⇒ 换端点即换模型，客户端只实现一套协议。

| 项 | 值 |
|---|---|
| 作用 | ① 意图分类快路径（先问决策模型，路由题达门槛即采纳，**省一次 LLM 分类调用**）② 专家调度判定面 |
| 配置键 | `decision.base_url` / `api_key_env` / `model` / `timeout` / `min_confidence` / `mode` |
| 三态模式 | `off`（缺省）· `shadow`（只记不采，先量一致率与延迟）· `active` |
| 工具面 | `decisionx` 的 `decide` 工具 |
| 指标 | `bianque_decision_total{result}` / `bianque_decision_latency_seconds` / `bianque_decision_state` |

**三个汇报时值得说的实测结论**：

1. **决策模型不是 chat 模型** —— 不生成散文、不接 messages，只做三原语判定（`choice` 选候选 / `score` 打有序档位 / `noul` 是否），**一次前向 pass 答完全部题**，每题带概率分布与校准置信度。故 `usage.output_tokens` 恒为 0。
2. **直答形态不成立** —— 决策模型在 51 条历史事故集上只有 **55~60% 准确率**，各档都有误接管 ⇒ 「形态 A（直答接管路由）」当前不可用。改走「形态 B（二分类门控）」后，门槛 0.6 时准确率 **92.7%**、覆盖 69.5%、误接管 3 条。
3. **自托管 Laya 有预热陷阱** —— 端点首次启动要加载检查点（实测数十秒~数分钟），快路径 5s 超时会把前几条真实输入全打成超时，表现为「配了但路由一点没变」的**静默假生效**。故决策端点必须**异步预热 + 退避重试**（预热不阻断启动，用独立长超时客户端）。

---

## 4. 身份与消息接入面

### 4.1 OIDC IdP 【可选】

| 项 | 值 |
|---|---|
| 作用 | 企业统一身份登录（替代本地账号） |
| 配置键 | `auth.oidc.issuer`（发现文档 `<issuer>/.well-known/openid-configuration`）· `client_id` · `client_secret` · `scopes`（缺省 openid profile email）· `username_claim` · `console_redirect` · `auto_link` |
| 组同步 | `auth.oidc.team_sync.enabled` / `auto_create` / `group_prefix` / `prune`（双向回收） |
| 配套 | `auth.jwt_secret`（HS256，cluster 全副本共享，缺失拒绝启动）· `auth.token_ttl`（缺省 12h）· 密码策略（bcrypt **硬封顶 72 字节**） |

### 4.2 IM 通道（四家）【可选，`notify.url` 空 = 不推送】

| 通道 | 实现 | 形态 |
|---|---|---|
| 企业微信 | `wecom.go` / `wecom_aibot.go` | webhook 推送 + aibot 双向对话 |
| 钉钉 | `dingtalk.go` | `dingtalk-stream-sdk-go` |
| 飞书 | `lark.go` | `larksuite/oapi-sdk-go/v3` |
| QQ | `qq.go` | — |

配置：`notify.url` · `notify.channel`（`wecom`\|`dingtalk`\|`feishu`\|`raw`）· `notify.base_url`（决策回链 `<base_url>/console#approval=<id>`）

### 4.3 反向代理（openresty / nginx）【反代部署必配】

- 配置：`security.trusted_proxies`（CIDR 列表）
- **不配的后果**：一律不采信 `X-Forwarded-For` ⇒ 匿名 IP 配额可被伪造 XFF 重置
- ⚠️ 未声明 `trusted_proxies` 的反代部署，**全站共享同一个反代 IP 桶**（限流按单一 IP 计）

### 4.4 Web 控制台 【随二进制，无额外部署】

- 技术栈：React 18 + Vite 6 + Ant Design 5 + zustand + react-markdown / remark-gfm / rehype-highlight + dayjs
- 构建产物 **embed 进 Go 二进制**（控制台静态资源随二进制发布）
- ⚠️ **改 `web/` 后 `make console-build` 与 `go build` 必须成对跑** —— 只跑一边 = 跑旧产物

---

## 5. 观测面

### 5.1 OpenTelemetry Collector 【可选，缺省关=noop 零开销】

| 项 | 值 |
|---|---|
| 作用 | 平台唯一的 trace 出口，向下游扇出 |
| 配置键 | `otel.enable` · `otel.endpoint` · `otel.protocol`（`grpc` 缺省 \| `http`=OTLP/HTTP protobuf，Langfuse/SaaS 类后端通用入口）· `otel.sample_ratio` · `otel.insecure` |
| 端口 | 4317（gRPC）· 4318（HTTP） |

拓扑：`bianque --OTLP--> otel-collector --扇出--> Langfuse` + `--> Jaeger`

### 5.2 Langfuse v4 — LLM 追踪 / 质量 / 成本 【可选】

**它自己是一整套 4 件套**（`deploy/compose/obs/docker-compose.obs.yml`）：

| 子件 | 镜像 | 作用 |
|---|---|---|
| Langfuse Web | `docker.langfuse.com/langfuse/langfuse:4` | UI（入口 3210） |
| Langfuse Worker | `langfuse-worker:4` | 异步处理 |
| ClickHouse | `clickhouse/clickhouse-server:25.12` | trace 存储（**带内存闸** `obs/clickhouse-limits.xml`，不与业务面抢内存） |
| Redis | `redis:7-alpine`（带 `requirepass`） | 队列/缓存 |
| MinIO | `minio/minio` | S3 兼容对象存储（事件/媒体上传） |
| PostgreSQL | 复用业务 PG（建 `langfuse` 库，备份链覆盖） | 元数据 |

### 5.3 Jaeger — 全量 span 检索 【可选】

`jaegertracing/all-in-one`，UI 16686，`COLLECTOR_OTLP_ENABLED=true`

### 5.4 Prometheus — 指标抓取 【可选】

- `/metrics` 由 ekit `hertz/metrics` 暴露（统一注册进 `ekitmetrics.Registry`，与 HTTP 中间件指标同源）
- 令牌：`security.metrics_token`（设置后 Prometheus 侧配 bearer_token，匿名抓取 401）
- 指标面含**模型名 / 调用量 / 成本 / 熔断态**等运营情报 ⇒ 公网可达部署建议启用令牌

### 5.5 syslog（RFC5424）— 审计外发 【可选】

- 配置：`audit.forward.syslog_addr`（host:port）· `audit.forward.syslog_network`（udp 缺省 \| tcp）
- 空 = 不发

### 5.6 审计 / 告警 Webhook — 出网 JSON POST 【可选】

- 配置：`audit.forward.webhook_url` / `webhook_secret`（配了则带 `X-Bianque-Signature: sha256=<hex>` HMAC-SHA256 签名头）· `audit.forward.batch_size` / `poll_seconds`
- 出站过 **netguard SSRF 守卫**

---

## 6. 工具面（11 个 MCP server，本仓自带 Go 二进制）

产物：`tools/dist/bianque-tools`（单二进制多子命令），配置面 `mcp.servers.<name>`。

| server | 作用 | 对外依赖 |
|---|---|---|
| **ask-ops** | 采集面（目标机信息采集） | SSH 凭证 |
| **security-assistant** | 只读安全采集 | SSH |
| **terminal-assistant** | 执行面（`shell_execute` / `service_manager`，带服务端黑名单 + 确认令牌） | SSH |
| **script-assistant** | 脚本环境信息 / 只读文件读取（脚本本体由 LLM 生成 + 内置校验） | SSH |
| **datasources** | 声明式数据源查询（6 类） | Prometheus/Loki/ES/n8n 等 |
| **sysprobe** | 确定性巡检分析器（12 检查器只读；`BQ_SYSPROBE_MOCK=1` 走固化样例） | 本机/容器自身 |
| **decisionx** | 决策模型面 `decide` | System One 端点（Jev/Laya） |
| **knowledge-base** | RAGFlow 检索 | RAGFlow |
| **browser-ops** | 浏览器自动化 | Chrome / Chromium（chromedp） |
| **a2a** | A2A 联邦桥：把远端 A2A agent 桥接为工具面 | 远端 A2A agent |
| **upgrade-assessor** | 升级评估 | — |

**治理口径（汇报要点）**：包声明的 MCP definition **缺省硬关** —— 装包 ≠ 开洞，激活 = conf 覆盖；`server: platform` 是内置工具的保留授予名，不是 MCP server。

---

## 7. 目标侧依赖（被诊断的资产）

| 目标 | 依赖形态 | 落地方式 |
|---|---|---|
| **SSH 目标机** | ask-ops / security / terminal / script 四个采集执行面 | 凭证平面 `ssh` 类型（多实例） |
| **Kubernetes 集群** | kubeconfig → K8s API | 凭证平面 `kubeconfig` 类型；**由凭证平面物化**到 `data/run/credentials/<instance_id>/<server>/kubeconfig/<凭证名>.yaml` |
| **k8sgpt sidecar** | HTTP MCP（集群诊断域） | 基础面 18089 + 集群变体 18090（`<base>@<集群凭证名>` 命名约定）；systemd unit：`deploy/systemd/k8sgpt-mcp.service` / `k8sgpt-mcp-rd2.service` |
| **JumpServer** | 堡垒机资产 | 凭证平面 `jumpserver` 类型 |
| **Chrome / Chromium** | browser-ops | chromedp 驱动 |
| **Jira / S3 / 通用 HTTP** | 集成型只读访问 | 凭据类型 `jira` / `s3` / `http_api` |

---

## 8. 构建与发布期依赖

| 类别 | 依赖 | 说明 |
|---|---|---|
| 语言 | **Go 1.27** | macOS 新 SDK 与 CLT linker 不兼容 ⇒ **一切 build/test 带 `CGO_ENABLED=0`** |
| 前端 | **Node ≥ 22** + npm/pnpm | React 18 / Vite 6 / TS 5.6 / antd 5 / vitest / eslint |
| IDL | **thriftgo v0.4.5** + apache/thrift | `make idl-gen && make ts-gen` **成对跑**（改 IDL 忘跑 ts-gen → go test 直接红） |
| 容器 | **Docker + docker compose** | 部署编排 |
| 编排 | **Kubernetes + Helm** | `deploy/kubernetes/helm/bianque`（deployment / service / ingress / configmap / secret / pvc） |
| 进程管理 | systemd / launchd | 单机部署形态（`deploy/systemd/`、`deploy/launchd/`） |
| 反代 | nginx / openresty | 前置代理 + `trusted_proxies` |

**Go 库依赖**（编译期，不是运行时服务）：`oekit/*` · `oagentkit/*` · `yi-nology/agent-harness` · `yi-nology/agent-memory` · `cloudwego/eino` · `mark3labs/mcp-go` 等。

---

## 9. 凭据平面支持的外部系统类型（15 种）

`internal/credentials/defs/*.yaml`：

`datasources` · `dingtalk` · `http_api` · `jira` · `jumpserver` · `kubeconfig` · `lark` · `llm_api` · `oauth2` · `qq` · `rag` · `s3` · `ssh` · `wecom` · `wecom_aibot`

主密钥：`BQ_CREDENTIAL_KEY`；密文落库 + 掩码语义 + staging 两段生效 + 审计事件。

---

## 10. 一页速查表

| 组件 | 角色 | standalone | cluster | 缺省状态 |
|---|---|---|---|---|
| LLM（OpenAI 兼容） | 生成/决策 | **必需** | **必需** | 必需 |
| SQLite | 主存储 | **必需** | — | 必需（standalone） |
| PostgreSQL | 主存储 | — | **必需** | cluster 必需 |
| Redis | 定时任务跨副本 | — | **必需** | cluster 必需 |
| NATS | 事件外发 | 可选 | 可选 | 关闭（零开销） |
| Milvus | 向量检索 | 可选 | 可选 | 关闭（回退 TF-IDF） |
| Embedding 端点 | 向量化 | 可选 | 可选 | 关闭 |
| 决策模型（Jev/Laya） | 意图快路径 | 可选 | 可选 | off |
| RAGFlow | 外部知识库 | 可选 | 可选 | 工具常开、无 key 报未配置 |
| datasources 六源 | 监控/日志查询 | 可选 | 可选 | 零实例 |
| OTel Collector | trace 出口 | 可选 | 可选 | 关闭（noop） |
| Langfuse 四件套 | LLM 追踪/成本 | 可选 | 可选 | 未部署 |
| Jaeger | span 检索 | 可选 | 可选 | 未部署 |
| Prometheus | 指标抓取 | 可选 | 可选 | /metrics 开放 |
| IM 四通道 | 审批/告警推送 | 可选 | 可选 | url 空=不推送 |
| OIDC IdP | 统一登录 | 可选 | 可选 | 本地账号 |
| SSH / K8s / JumpServer | 目标侧 | 按需 | 按需 | 按需 |
| Chrome | browser-ops | 按需 | 按需 | 按需 |

---

## 附：证据索引

| 内容 | 位置 |
|---|---|
| 配置键权威清单（226 键） | `docs/CONFIG_REFERENCE.md`（由 `make config-ref` 从 `internal/conf` 结构体生成） |
| 单机真实配置 | `etc/config-local.yaml` |
| 集群真实配置 | `etc/config-cluster.yaml` |
| 生产配置模板 | `deploy/compose/config-prod.yaml.example` |
| 部署编排 | `deploy/compose/docker-compose.yml` · `deploy/docker-compose.yml` · `deploy/kubernetes/helm/bianque/` |
| 观测栈编排 | `deploy/compose/obs/docker-compose.obs.yml` · `deploy/compose/obs/otel-collector-config.yaml` |
| 工具面清单 | `tools/catalog/catalog.go` · `tools/servers/` |
| 凭据类型 | `internal/credentials/defs/` |
| 决策模型设计 | `docs/SYSTEM_ONE_TWO_DESIGN.md` · `internal/decision/` · `tools/servers/decisionx/` |
| 外部接入面 | `docs/EXTERNAL_INTEGRATION.md` |
| 观测运行手册 | `docs/OBSERVABILITY_RUNBOOK.md` |
