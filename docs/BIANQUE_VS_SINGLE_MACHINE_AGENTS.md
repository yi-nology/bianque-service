# 扁鹊为什么是「企业级分布式」，OpenCode 这类单机助手差在哪

> 时效：2026-11-25，基于 service 仓 `main`（批679 后）。所有引用为实际文件锚点，
> 行号随提交漂移，以函数/结构名为准。版本面取自 `go.mod`：`goagent-kernel v0.74.0`、
> `goagent-runtime v0.6.4`、`oagentkit/*`（agent v0.15.0 / llm v0.27.0 / queue v0.12.0 /
> toolgate v0.17.4 / mcpkit v0.14.0 / guardx v0.29.0 …）。

## 一、一句话结论

**单机助手（OpenCode/Claude Code 这类终端编码 agent）的会话活在进程里；扁鹊的会话活在
PostgreSQL 的台账里。** 这是架构层的分水岭：前者把「一次对话」实现为一个进程生命周期，
后者把「一次对话」实现为一串可跨副本认领、可续跑、可审批、可审计的数据库行。扁鹊的
「企业级分布式」不是把单机程序复制成多份，而是从存储模型、选主、事件扇出、执行治理四层
自底向上按服务端多租户形态设计的结果。

## 二、七个维度对照

| 维度 | 单机终端助手 | 扁鹊 |
|---|---|---|
| 会话归属 | 进程内存 / 本地文件，进程退出即终结 | PG 台账 `bq_*`：输入队列 `bq_session_input`、事件台账 `bq_event`、终态 Outbox、快照 |
| 生命周期 | 绑定终端进程 | 排队 → 认领 → 执行 → 收尾 → 续跑预算，全部落库，副本崩溃可被其他副本接手 |
| 用户与权限 | 单用户，本机权限 | IAM（JWT/SM2/OIDC）、租户策略、准入（admission）、配额、license、按用户资产作用域 |
| 执行治理 | 本地直接执行 shell/文件 | 审批闸门（超时默认拒绝、高危双人双确认、独立审批人、fast-track）+ 确定性执行器 + 审计链 |
| 并发与扩展 | 单进程 | 多副本：确定性选主 + PG 租约，全局作业与每副本作业分离门控 |
| 事件与观测 | stdout/TUI 渲染 | 事件台账 + Outbox + SSE（每副本补灌桥）+ NATS 外发 + metrics + 模型可见请求存档 |
| 工具面 | 本地 shell/文件系统 | MCP 工具池 + toolgate policy 门 + guardx rbac + 凭证平面（密钥永不进 LLM 上下文） |

补充一个诚实的口径：**扁鹊也有 standalone 单机形态**（零依赖单文件交付），但它不是"另一套
代码"，而是同一套会话台账模型的退化形态——把 PG 换成 SQLite、关掉选主即可。单机助手则相反：
架构上把状态绑死在本机，上产线要重写会话与事件模型。

## 三、"分布式"到底分布在哪：四个机制

### 3.1 会话是台账，不是进程

- 排队输入逐条记账在 `bq_session_input`（`internal/engine/scheduler/queue/queue.go`），
  `HandleTask` 认领消费、收尾结算、续跑预算。
- 终态写入 = **条件迁移 + Outbox 行同一事务**
  （`internal/repo/finalize_outbox.go`，kernel `reconcile.FinalizeStore` 收编）：「写不进去」
  （故障）与「他方已处理」（正常竞态）可分辨；孤儿环节行由 `SettleOrphanSteps` 独立结算。
- Runner 的任务清单（todo）缺省进程内，**水平扩展经 `WithTodoStore` 换 PG 后端**
  （`internal/engine/runner/runner.go` Runner 定义处注释）。

### 3.2 多副本：确定性选主 + PG 租约

- 租约存储委托上游 `oagentkit/queue/pglease`（表 `bq_lease`），`expires_at` 以 **DB 时钟**
  为准——多副本应用时钟漂移不会等量放大租约（`internal/cluster/leasestore.go`）。
- 控制面 leader 门（`internal/leader/leader.go`）：候选集 = 心跳新鲜实例 ∪ {本副本}，
  leader = 字典序最小，**无需互斥锁、无需网络协调**，复用 `bq_instance_heartbeat` 不新增状态面。
  失败开放（fail-open）：心跳读不到就自任 leader——控制面作业幂等，多跑只是浪费，
  静默停摆不可恢复。
- 全局作业（审批到期清扫/事件保留清扫/审计外发/在线评测）leader 门控；**每副本作业**
  （SSE event-tail 补灌桥）绝不门控，否则非 leader 副本的客户端永远收不到他副本事件
  （`background.go` 注释明确区分两类作业）。

### 3.3 事件跨副本：进程内总线 + 每副本补灌桥

- kernel `eventbus.Hub` 是进程内按会话键控分发（122 处 import，是全库事件脊柱）。
- 事件先落 `bq_event` 拿自增 ID，SSE 单路桥接；**event-tail 尾随器骨架已下沉
  kernel `eventbus.Tailer`**，本副本客户端靠本副本 tail DB 把他副本事件再灌进本地 Hub
  （`background.go` + `event_tail_store.go`）——这是"分布式 SSE"的关键拼图。

### 3.4 执行治理与失效边界

- 审批：`ApprovalSvc` 支持独立审批人（`RequireSeparateApprover`）、fast-track 低风险
  短超时档、ask_user 提问窗（`run_services.go` 装配段）。
- 凭证平面：kubeconfig/SSH 密钥托管加密落库，按需物化给 MCP 工具进程，LLM 与 API
  见不到明文；BYO LLM 端点同走凭证解析缝（runner `byoState`）。
- 失效边界：leader fail-open、孤儿环节结算、续跑预算、协议重试守卫（`roundguard`）。

## 四、三组件分工与调用面

定位口诀：**oagentkit = 算法件，goagent-kernel = 机制件，goagent-runtime = 下游执行件。**

### 4.1 oagentkit（算法件）——被当"库"调

| 子包 | 用途 | 引用密度与典型调用点 |
|---|---|---|
| `agent/agentrun` | ReAct 回合循环（回落路径的执行核） | 9 处 |
| `agent/router` / `agent/clarify` | 意图分类算法（置信度门槛自守）与消歧 | 7 处，`internal/engine/scheduler/intent/intent.go` |
| `llm` / `llm/decision` | 模型路由、System One 决策面算法 | 9+6 处 |
| `mcpkit/mcp` | MCP 工具池（stdio/HTTP 池化、装饰链宿主） | 20 处，`runner.pool` |
| `toolgate/policy` | 工具策略门：只读注解、操作审计门 `policy.Gate` | 20 处 |
| `guardx` | 日志脱敏 `logredact`、工具失败 `toolfail`、rbac | 17+4+2 处 |
| `queue` | `pglease` 租约 + `worker.LeaderElector` | `internal/cluster`、`run_services.go` |
| `rag` / `rag/milvus` | 检索增强（知识飞轮） | 14+5 处 |
| `skillkit` | 技能全文静态注入 / pack 装配 | 9+6 处 |
| `textx/textutil` | 文本处理算法件 | 43 处 |

### 4.2 yi-nology/goagent-kernel（机制件）——被当"骨架"接

| 子包 | 用途 |
|---|---|
| `eventbus` | 进程内总线 + Tailer（SSE 桥/跨副本补灌），全库事件脊柱（122 处） |
| `protocol` | `Report`/`ChartSpec` 消息契约：编排、专家、执行器三者会合点（93 处） |
| `scheduling` / `dispatch` / `statemachine` | 环节调度、分发、状态机机制族 |
| `ptc` | 程序化工具编排（runner `OnPtcRun` 回 `ptc.Result`） |
| `spill` / `drain` / `deadline` / `steer` | 溢出转储、收尾排空、环节死线、中途转向机制族 |
| `finalize` / `reconcile` | 终态收口 + Outbox 对账契约（批596 收编） |
| `roundguard` | 回合预算守卫（loop 路径 MaxRounds 语义） |
| `contract` / `archcheck` | 内核契约 + 架构政策检查件 |

### 4.3 yi-nology/goagent-runtime（下游执行件）——被当"适配面"嵌

runtimeface 适配层（`internal/engine/runtimeface/`）把 eino 模型面翻译进 runtime：

- `model.go` `EinoModel`：eino `chat.Model` 语义 → runtime `chat.Model`（ToolName 历史反查、
  Parameters jsonschema、WithTools 后 Generate；无工具面 fail-closed）。
- `tools.go`：eino 工具 → `pipeline.Tool`（含装饰后的执行体）。
- `loop.go` `RunLoop(LoopSpec)`：内存 checkpoint（单次运行自足）、`MaxRounds` 经 roundguard、
  事件经 `Emitter` 映射回 agentrun.Event 同形观测词表 + usage 归因、per-call `ModelOptions`。

### 4.4 一次用户输入的调用链

```
HTTP/SSE (biz/handler)
  → service 层校验+准入 → bq_session_input 队列（PG 记账）
  → scheduler.HandleTask 认领消费
  → intent 八层路由（硬规则→消歧→P0→embedding 语义层→决策面→LLM 面→词表仲裁→显式域词优先）
      算法来自 oagentkit/agent（router.Classify + min_confidence 自守）
  → 选定专家 → runner.Run：
      prompt 组装（soul/prompt/defense/skills/memory/todo/query/tools 段）
      → 工具绑定（mcpkit Pool + 内置工具注册表 + toolgate policy 门）
      → 双路执行：
          缺省  goagent-runtime agentloop（runtimeface.RunLoop）
          回落  oagentkit agentrun（逃生门 DisableAgentLoop=true / 工具形态或 MaxIterations 不满足）
  → 事件回调 OnEvent(agentrun.Event) → kernel eventbus.Hub → SSE + bq_event 落库
      → event-tail 跨副本补灌
  → 终态：条件迁移 + Outbox 行同一事务 → NATS 外发、审计外发（leader 门控）
```

## 五、单机助手若要上产线，缺的是这四层

不是缺功能，是缺**架构前提**：台账型会话存储、跨副本事件扇出、服务端执行治理
（审批/凭证/审计）、平台化资产分发（hub 市场装包 + seed 内嵌 + 装配血缘）。
扁鹊把这四层做进了地基，所以"standalone 只是配置退化，cluster 是原生形态"。

## 附：关键文件索引

- `go.mod` — 三组件版本面
- `run.go` / `run_services.go` — 组合根与装配段（LeaderElector、审批、NATS、可观测）
- `internal/leader/leader.go` — 确定性选主 + fail-open
- `internal/cluster/leasestore.go` — pglease 委托（DB 时钟）
- `internal/engine/scheduler/intent/intent.go` — 八层路由决策链
- `internal/engine/scheduler/queue/queue.go` — 会话输入队列消费/结算/续跑预算
- `internal/repo/finalize_outbox.go` — 终态条件迁移 + Outbox 同事务
- `internal/engine/runner/runner.go` — RunRequest/Runner、双路开关、工具面
- `internal/engine/runtimeface/loop.go` — agentloop 装配（LoopSpec/RunLoop）
- `background.go` — 事件总线、event-tail 补灌桥、全局/每副本作业门控
- `docs/ARCHITECTURE.md` — 全库调用链走读（2026-09-15 时点）
- `docs/SYSTEM_INTRO.md` — 对外口径（望闻问切/治理前置/权限即拓扑）
