# Langfuse 观测接入 + 可部署化（批次五百九十三）

> 2026-11-17。用户令「接入 langfuse 等可观测能力 对于部署这块也帮我弄下」。
> 本文是设计单源；实施细节以代码注释与 `docs/OBSERVABILITY_RUNBOOK.md` 为准。

## 1. 现状（实读结论）

观测面此前已有两批基础：

- 批次一百八十八（R6）：`otel.protocol=http` + `otel.headers`（Langfuse Basic Auth）、
  `gen_ai_client_*` Prometheus 指标、`docs/OBSERVABILITY_EXIT_20261006.md`。
- 批次三百一十三：215 上部署 Langfuse v4 + OTel Collector + Jaeger 全栈，
  `deploy/compose/obs/` 模板与 `docs/OBSERVABILITY_RUNBOOK.md`。

但**两处结构性缺口**：

1. **trace 里没有 LLM 调用**。全仓 span 只有 `intent.route` / `agent.<slug>` /
   `tool_call.<tool>`（`internal/engine/scheduler/flow/observe.go`），
   prompt / completion / token / 模型名 / 成本**都不进 trace**。
   Langfuse 的核心价值是 generation 级视图；没有它，Langfuse 里只能看到
   「哪个专家跑了多久」，看不到「每次 LLM 调用说了什么、花了多少」。
   `gen_ai_*` 只在 Prometheus 指标面。
2. **观测栈默认随业务栈一起起**。观测服务内联在
   `deploy/compose/docker-compose.yml`，`up -d` 即占 ~1.5–2GB；
   2026-10-12 的 215 swap 颠簸就是被它放大，随后被 `compose stop` 止血。
   另有 215 硬编码（`NEXTAUTH_URL: http://10.44.129.215:3210`）、
   `.env.example` 缺全部 `LANGFUSE_*`、镜像 tag 与现实不符
   （`minio/minio` 已从 Docker Hub 下架、`jaeger 1.72` 不存在）。

## 2. 目标与非目标

**目标**

- 一轮会话 = 一条 Langfuse trace；每次 LLM 调用 = 一条 `generation`；
  agent/tool 层级保留（Jaeger 仍可全量检索）。
- 内容采集**显式开关**、**缺省关**、开启时**脱敏 + 截断**、启动留痕。
- 观测栈**默认不随业务起**；按需叠加，带资源上限；生产/本机同一套文件。
- 一键部署与验收（幂等、失败非零）。

**非目标**

- 不引入 Loki / 日志聚合（日志与事件面已有；YAGNI）。
- 不做 Langfuse 的 prompt 管理/数据集/评测 API 对接（本仓已有 eval 面）。
- 不改 Jaeger（内存存储、重启即清）与 collector 扇出拓扑。

## 3. 代码设计

### 3.1 配置（`internal/conf`）

`OTelConfig` 新增：

| 键 | 类型 | 缺省 | 语义 |
|---|---|---|---|
| `capture_content` | `*bool` | `false` | 是否把 prompt/completion/tool 参数与结果写进 trace |
| `content_max_chars` | `int` | `4000` | 单条正文上限（rune），超出截断并留痕 |

缺省关的理由：trace store 是**新增永久留存面**，与事件面/审计链同级。
显性化（门禁纪律「配置齐即激活须显性化」）：

- `otel.enable=true` 且 `capture_content=false` → 启动 INFO：Langfuse 只有元数据；
- `capture_content=true` → 启动 WARN：正文（已脱敏、截断 N 字符）进入 trace store。

### 3.2 Generation span（**上游实现**：`oagentkit/llm` v0.27.0 `obsx.NewOTelGenerationHandler`）

> 初版曾住在 `internal/llm/langfuse.go`（批次五百九十三首版）；同日按用户令上游化
> ——issue `oagentkit/llm#216` → PR #218 → tag **v0.27.0** 发布后本仓删除本地实现，
> 改为 `obsx.NewOTelGenerationHandler(obsx.GenTraceOptions{...})`（仓纪律：只认发版 tag，
> 不引 replace）。宿主只注入三样语义：`Sanitize`（guardx/logredact → kernel/pii，上游
> 不引宿主 PII 库）、`Labels`（`akllm.UsageLabelsFrom`，与账本读同一份归因快照）、
> `ModelName`（选链回填的实际模型名）；属性前缀 `bq`、`gen_ai.system=bianque`。

与 `NewUsageHandler` / `NewTracingHandler` 并列注册在 `run_services.go` 的
`setupObservability`。仅在 `otel.enable && endpoint != ""` 时注册（otel 关时零开销，
不做消息序列化）。

四路回调（eino）：

| 回调 | 行为 |
|---|---|
| `OnStart` | 组件过滤 `components.ComponentOfChatModel`；开 span `chat <model>`；写 Langfuse/GenAI 属性；把 span 存 ctx |
| `OnEnd` | 取输出消息正文 + `obsx.TokenUsageOf`；写 output/usage/finish；End |
| `OnError` | `langfuse.observation.level=ERROR` + status message + `RecordError`；End |
| `OnEndWithStreamOutput` | **异步**排空副本流（`oekit/concurrency/async`），累计 delta 正文与末帧 usage；收口后写属性并 End。同步排空会把真流式阻塞成全量（上游实弹） |

属性词表（Langfuse OTel 规范，2026-11-17 实读官方文档）：

- `langfuse.observation.type=generation`
- `langfuse.observation.input` / `output`（JSON 字符串）
- `langfuse.observation.model.name` / `gen_ai.request.model`
- `gen_ai.operation.name=chat`、`gen_ai.system=bianque`
- `gen_ai.usage.input_tokens` / `gen_ai.usage.output_tokens`
- `langfuse.observation.usage_details`（JSON：input/output/total/cached/reasoning）
- `gen_ai.response.finish_reasons`
- `langfuse.session.id`、`bq.session_id` / `bq.case_id` / `bq.step_id` / `bq.agent`

归因复用既有 `Attribution`（ctx 注入），模型名以归因为准、`in.Config.Model` 回填。

### 3.3 Trace 根与既有 span 富化（`flow/observe.go`）

- `TurnSpan(ctx, sid, cid, input)`：`HandleTask` 认领后开启 `bianque.turn`
  根 span，带 `langfuse.session.id`、`langfuse.observation.input`（采集开关内）；
  收口写 `langfuse.trace.name=<路由目标>` 与 `langfuse.observation.output`（终报摘要）。
- `agent.<slug>` → `langfuse.observation.type=agent`
- `tool_call.<tool>` → `langfuse.observation.type=tool`，并带
  `langfuse.observation.input`（参数）/ `output`（结果）
- `intent.route` → `langfuse.observation.type=chain`
- 所有 span 带 `langfuse.session.id`（Langfuse 才能把多条 trace 归入同一 session）

`steps_llm.go` 的 `runCtx` 改为派生自 `obs.base`（step span ctx）——
否则 generation span 与 agent span 是兄弟而非父子（现有实现已把 agent span ctx 丢弃）。

### 3.4 脱敏与截断

顺序按仓内既有纪律（`webhook_svc.go`）：**值模式 `logredact` → PII `pii`**。

- `logredact.Redact(s)`：`password=xxx` 等值形态；
- `pii.Apply(pii.SurfaceOutput, s)`：手机号/证件/邮箱等；
- 截断：按 rune 计数，尾部追加 `…[truncated N chars]`（截断事实留痕，不静默丢尾）。

采集开关关时：只写 `*_len`（rune 数），不写正文。

### 3.5 架构与策略

- handler 住 `internal/llm`：`logredact`（`ext:github.com/oagentkit`）与
  `pii`（`ext:github.com/yi-nology/goagent-kernel`）均已在该模块 requires 内；
  eino 为普通第三方（默认放行）。**`architecture-policy.yaml` 零改动**。
- `contract.Deps` 新增 `OTelCaptureContent bool` / `OTelContentMaxChars int`，
  由 `run.go` 装配；flow 侧只读。

## 4. 部署设计

### 4.1 Compose 分层（单一事实源）

```
deploy/compose/
├── docker-compose.yml                 # 业务栈（零观测服务）
└── obs/
    ├── docker-compose.obs.yml         # Langfuse v4 + collector + Jaeger
    ├── docker-compose.metrics.yml     # Prometheus + Grafana（可选）
    ├── otel-collector-config.yaml
    ├── clickhouse-limits.xml
    ├── prometheus.yml / prometheus-rules.yml
    └── grafana/…                      # datasource + dashboard 供给
```

- 「全栈」= `-f docker-compose.yml -f obs/docker-compose.obs.yml`
- 「指标面」再叠 `-f obs/docker-compose.metrics.yml`
- 合并后项目名沿用主文件的 `name: bianque`，默认网络共享，卷名不变
  （`bianque_langfuse_*` 存量卷直接复用）。
- 旧 `obs/obs-services.yaml` 是「贴进主文件」的片段副本（双源漂移风险），删除。

### 4.2 资源闸

`deploy.resources.limits`（cpus/memory）：web 512M、worker 512M、
ClickHouse 768M（+ `clickhouse-limits.xml` 线程池 4）、Redis 128M、
MinIO 256M、collector 256M、Jaeger 256M、Prometheus 256M、Grafana 256M。

### 4.3 镜像现实（2026-11-17 实测）

| 服务 | 镜像 | 说明 |
|---|---|---|
| Langfuse | `docker.langfuse.com/langfuse/langfuse:4` | 官方 registry 可达 |
| Worker | `docker.langfuse.com/langfuse/langfuse-worker:4` | 同上 |
| ClickHouse | `clickhouse/clickhouse-server:25.12` | 存在 |
| Redis | `redis:7-alpine` | 存在 |
| **MinIO** | `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` | **官方 `minio/minio` 已下架（Docker Hub 404）**，改用社区延续镜像 |
| Collector | `otel/opentelemetry-collector-contrib:0.145.0` | 存在 |
| Jaeger | `jaegertracing/all-in-one:1.76.0` | `1.72` 不存在（tag 形如 `1.76.0`） |

### 4.4 部署脚本 `scripts/deploy-obs.sh`

- `--dir <部署根>`（缺省 `/opt/bianque`）、`--metrics`（含 Prometheus/Grafana）、
  `--check`（只验收）。
- 幂等：`.env` 中缺失的 `LANGFUSE_*` 才生成（`openssl rand`），已存在不覆盖。
- 建 `langfuse` 库（存在即跳过）。
- 起栈后验收：Langfuse `/api/public/health`、Jaeger `/api/services`、
  collector `:8888/metrics`、Prometheus `/-/ready`（启用 metrics 时）。
- 任一项失败 → 非零退出并打印定位命令。

## 5. 验收

1. 单测：generation span 的八态在上游
   （`oagentkit/llm/obsx/otelgen_test.go`：非流式/关采集/无脱敏按不采/流式不阻塞+
   全文/错误/脱敏/截断且 JSON 合法/非模型组件过滤）；本仓只钉宿主注入面
   （`internal/llm/trace_text_test.go`：logredact→pii 脱敏、rune 截断留痕）。
2. 本机全栈：PG + obs overlay；沙盘实例（`BQ_LLM_MOCK=1`）跑一轮会话；
   - Langfuse `/api/public/traces` 有 trace；
   - `/api/public/observations` 有 `GENERATION`，含 model/token/脱敏正文；
   - Jaeger `/api/traces?service=bianque` 有 span 树（turn→agent→tool/generation）；
   - Prometheus `targets` 全 up（启用 metrics overlay 时）。
3. `go build ./...`、受影响包 `go test`、`make architecture-check` 全绿。

## 6. 风险与取舍

- **流式排空**：必须异步；同步会让首分片延迟=全程生成时间（上游实弹）。
- **正文入库**：缺省关；开启时脱敏 + 截断 + 启动 WARN。采集面含用户输入与工具
  输出，trace store 的访问控制与留存期由部署侧负责（Langfuse 项目设置）。
- **Langfuse v4 首次启动慢**（ClickHouse 迁移 1–3 分钟）：验收脚本必须轮询。
- **215 当前不可达**（跳板 `bridge-work` 离线）：本批不触碰生产；交付可执行命令。
- **成本数字**：本批不向 span 写 `cost_details`（定价在调度器侧、时序上晚于
  span 收口）；Langfuse 侧按模型定价配置计算，runbook 注明。