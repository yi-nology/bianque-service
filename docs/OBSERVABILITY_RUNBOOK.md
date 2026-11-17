# 观测面 RUNBOOK（Langfuse + OTel + Jaeger [+ Prometheus/Grafana]）

批次三百一十三建立（215 生产）；批次五百九十三重写：补 LLM generation span、
观测栈拆为 overlay（默认不占内存）、去 215 硬编码、修正镜像现实、加指标面。

## 架构

```
bianque ──OTLP(4317 grpc / 4318 http)──> otel-collector ──┬─> Langfuse（LLM 追踪/质量/成本）
                                                          └─> Jaeger（全量 span 检索）

bianque ──/metrics(Bearer 可选)──> Prometheus ──> Grafana（可选指标面）
```

一层 trace 长这样（一次会话轮 = 一条 trace，多轮按 `langfuse.session.id` 归会话）：

```
bianque.turn                      ← 轮次根 span（trace 名=路由目标）
├── intent.route                  ← 意图路由（langfuse type=chain）
├── agent.<slug>                  ← 环节（type=agent）
│   ├── chat <model>              ← 每次 LLM 调用（type=generation，含 token/正文）
│   └── tool_call.<tool>          ← 每次工具调用（type=tool，含参数/结果）
└── agent.<defender> …
```

## 代码侧开关（`etc/config-<env>.yaml`）

```yaml
otel:
  enable: true
  endpoint: otel-collector:4317     # 容器网络内；本机裸跑用 127.0.0.1:4317
  insecure: true                    # 内网明文；collector 走 TLS 才设 false
  sample_ratio: 1.0                 # <1 则 trace 抽样（Langfuse 看到的是样本）
  capture_content: true             # ⭐ 缺省 false：true 才把 prompt/completion/工具参数结果写进 trace
  content_max_chars: 4000           # 单条正文上限（rune），超出截断并在尾部留痕
```

- **`capture_content` 缺省关**：trace store 是新增永久留存面（与事件面/审计链同级），
  不开 = Langfuse 只有元数据（模型/token/耗时/finish_reason）+ 正文长度。
- 开启后正文先过 `logredact`（值模式）→ `pii`（手机号/证件/邮箱）再截断——
  **不是原文直出**。
- 两个方向都有启动留痕：开=true 打 WARN（正文进 trace store），otel 开但
  capture=false 打 INFO（只有元数据），capture=true 但 otel 没启用打 WARN（配置错位）。
- 改完重启 bianque 进程生效（排水窗内重启，见部署 runbook）。

## 部署（生产 / 本机同一套文件）

观测服务**不在主 compose 里**：`docker-compose.yml` 只有业务栈，观测面按需叠加。

```bash
cd deploy/compose

# ① 只起业务栈（零观测服务，内存零占用）
docker compose up -d

# ② 起观测面（Langfuse+collector+Jaeger；复用主 compose 的 postgres，库 langfuse）
scripts/deploy-obs.sh --dir .            # 幂等：缺密钥才生成、建库、起栈、验收
# 等价手工形态：
#   docker compose -f docker-compose.yml -f obs/docker-compose.obs.yml up -d langfuse-clickhouse … jaeger

# ③ 指标面（可选，Prometheus+Grafana）
scripts/deploy-obs.sh --dir . --metrics

# 只验收（不起栈、不改 .env）
scripts/deploy-obs.sh --dir . --check [--metrics]
```

生产（215）的 `--dir` 是 `/opt/bianque`（缺省值）。**同步新文件到部署机**：
`obs/docker-compose.obs.yml`、`obs/docker-compose.metrics.yml`、`obs/prometheus*.yml`、
`obs/grafana/`、`obs/secrets/`、`scripts/deploy-obs.sh`，并更新 `.env`（模板见
`deploy/compose/.env.example` 的 `LANGFUSE_*` / `GRAFANA_*` 段）。

### 从「内联形态」迁移（215 现役是内联）

旧 compose 把观测服务内联在主文件里。同步新文件（主 compose 不含观测段）后：

1. 旧容器变成 compose 的 orphan，但**继续运行**——`deploy-215.sh` 只
   `up -d bianque`、不带 `--remove-orphans`，不会删它们；
2. 跑一次 `scripts/deploy-obs.sh --dir /opt/bianque`：overlay 里同名 service 会
   接管（同名容器被 recreate），卷 `bianque_langfuse_*` 名称不变 ⇒ **历史数据保留**；
3. 之后观测面生命周期只由 overlay 管（业务发版脚本不碰观测容器）。

### 资源闸

每个观测/指标容器都有 `deploy.resources.limits`（web/worker 768M、ClickHouse 768M
+ 线程池 4、Redis 192M、MinIO 256M、collector 256M、Jaeger 256M、Prometheus 512M、
Grafana 256M）。**观测面可以慢，不能拖垮业务**——爆内存应该 OOM 自己而不是把宿主
拖进 swap（2026-10-12 的 215 swap 颠簸就是观测栈内联在主 compose 里放大的）。

### 镜像现实（2026-11-17 实测，勿按旧记忆）

| 服务 | 镜像 | 说明 |
|---|---|---|
| Langfuse | `docker.langfuse.com/langfuse/langfuse:4` | 官方 registry 可达 |
| Worker | `docker.langfuse.com/langfuse/langfuse-worker:4` | 同上 |
| **MinIO** | `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` | **官方 `minio/minio` 已从 Docker Hub 下架（404）**；215 那份是存量缓存。社区延续镜像同 CLI/env |
| Jaeger | `jaegertracing/all-in-one:1.76.0` | **tag 是 `1.76.0`**；`1.72` 不存在（批次三百一十三踩过） |
| ClickHouse | `clickhouse/clickhouse-server:25.12` | — |
| Collector | `otel/opentelemetry-collector-contrib:0.145.0` | — |
| Prometheus | `prom/prometheus:v3.1.0` | — |
| Grafana | `grafana/grafana:11.5.0` | — |

内网离线/镜像源受限时全部可用 `.env` 覆盖（`LANGFUSE_IMAGE`/`MINIO_IMAGE`/`JAEGER_IMAGE`…）。

## 访问面

| 面 | 地址 | 鉴权 |
|---|---|---|
| Langfuse UI | `http://<host>:3210`（`LANGFUSE_PORT`/`LANGFUSE_BIND` 可覆盖） | 登录（`.env` 的 `LANGFUSE_INIT_USER_EMAIL`/`_PASSWORD`） |
| Jaeger UI | `http://127.0.0.1:16686`（SSH 隧道） | 无鉴权故只绑 localhost |
| OTLP 入口 | `127.0.0.1:4317/4318` | 仅宿主本地（bianque 走容器网直连 collector 服务名） |
| Prometheus | `http://127.0.0.1:9090`（SSH 隧道） | 缺省只绑 localhost |
| Grafana | `http://127.0.0.1:3000`（SSH 隧道） | `GRAFANA_ADMIN_USER`/`GRAFANA_ADMIN_PASSWORD`（无缺省口令，未配对 compose 报错） |

## 密钥与项目

全部在部署目录 `.env`（`LANGFUSE_*` / `GRAFANA_*`；`deploy-obs.sh` 缺才生成，已有值
不覆盖——轮换 `NEXTAUTH_SECRET` 会让登录态失效、轮换 `ENCRYPTION_KEY` 会让已存凭据失效）。

- 项目键对：`LANGFUSE_PK`/`LANGFUSE_SK`（Langfuse 项目 `proj-bianque-llm`）；
  `LANGFUSE_AUTH_B64 = base64(pk:sk)`（collector 出口认证，脚本自动算）。
- `LANGFUSE_DATABASE_URL`：脚本按 `POSTGRES_PASSWORD` 自动拼（URL 编码已处理）。
- 指标面：`METRICS_TOKEN` 必须与 `etc/config-prod.yaml` 的 `security.metrics_token`
  一致；脚本写入 `obs/secrets/metrics_token`（空文件=匿名抓取；令牌本身不入库）。

## 验证

```sh
# Langfuse 追踪到位（跑一轮会话后；用 .env 的 PK/SK）
curl -u "$LANGFUSE_PK:$LANGFUSE_SK" http://127.0.0.1:3210/api/public/traces | head -c 300
# → trace 里应有 observations：GENERATION（chat <model>，含 usageDetails）与 SPAN（agent/tool）

# Jaeger 检索（SSH 隧道后）
curl 'http://127.0.0.1:16686/api/traces?service=bianque&limit=5'

# 观测栈自检
scripts/deploy-obs.sh --dir /opt/bianque --check

# 指标面
curl -s http://127.0.0.1:9090/api/v1/targets | grep -o '"health":"[a-z]*"'
```

## 故障速查

| 症状 | 查法 |
|---|---|
| Langfuse 无追踪 | collector 日志（exporter 401=BASE64 键对不匹配；404=ENDPOINT 拼写）→ web 日志（迁移未完）→ `docker compose ps` 看 langfuse-web 健康 |
| Langfuse 有 trace 但没有 generation | `capture_content` 与该无关：generation 在 otel 真启用时就产（正文才受开关控制）。查 bianque 日志有无 otel 初始化失败；collector 是否收到 span |
| trace 有 generation 但没正文 | `capture_content` 未开（缺省 false）；启动日志有 INFO 提示。开了仍无正文=消息序列化失败（日志无专门输出，先查 span 上 `langfuse.observation.input_length` 是否 >0） |
| Langfuse 一条 trace 一个孤岛（session 不聚合） | `langfuse.session.id` 属性缺失——检查 bianque 是否跑在本批之后的版本（turn span 才有该属性） |
| web 起不来 | `docker compose logs langfuse-web`：DATABASE_URL 指向 langfuse 库、clickhouse 健康、`HOSTNAME: 0.0.0.0`（Next standalone 被 docker HOSTNAME 钉死容器 IP 的旧坑） |
| ClickHouse OOM | `obs/clickhouse-limits.xml` 闸值；`docker stats` 确认 768MB 内 |
| bianque 无 span | config otel.enable=true 已重启？collector 4317 通？`docker compose exec -T bianque /bin/sh -c 'wget -qO- otel-collector:4317'` 探连通 |
| Prometheus target down | `obs/secrets/metrics_token` 是否存在；token 与服务端 `security.metrics_token` 是否一致（空文件应对匿名模式） |
| 磁盘增长 | `langfuse_minio_data` + `langfuse_clickhouse_data` 卷——Langfuse 项目设置里配事件留存期 |

## 拆除与回滚

```sh
cd /opt/bianque
# 只停观测面（业务栈不受影响）
docker compose -f docker-compose.yml -f obs/docker-compose.obs.yml stop \
  langfuse-web langfuse-worker langfuse-clickhouse langfuse-redis langfuse-minio otel-collector jaeger
# 指标面
docker compose -f docker-compose.yml -f obs/docker-compose.metrics.yml stop prometheus grafana

# 彻底拆除：rm -f 上述容器 + 删卷（langfuse_* / prometheus_data / grafana_data）
#              + config 里 otel.enable=false 后重启 bianque
```

批次三百一十三留下的 215 回滚点（`docker-compose.yml.bak-pre-obs` / `.env.bak-pre-obs` /
`etc/config-prod.yaml.bak-pre-obs`）仍然有效；但**旧 compose 是内联形态**，本批之后
的形态是 overlay，回滚时注意文件结构已变（回滚到旧 compose 会把观测服务重新内联）。