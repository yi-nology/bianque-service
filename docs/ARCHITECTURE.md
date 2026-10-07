# 扁鹊 · 架构梳理（2026-09-15）

> 本文是全库调用链的走读文档：从启动装配到一条用户消息的完整生命周期，再到各子系统的调用思路、
> 设计不变式与已知的张力点。所有引用为 `file:line`（行号为梳理时点，后续提交可能漂移，以函数名为准）。
> 设计 spec 汇总见 `docs/superpowers/specs/`，系统介绍（对外口径）见 `docs/SYSTEM_INTRO.md`。
>
> **时效说明（2026-10-07）**：本文为 2026-09-15 时点走读，其后增量（IM 通道/工作流统一面/
> 凭证 OAuth2/混合检索/记忆语义化/观测出口等）以 [`CHANGELOG.md`](../CHANGELOG.md) 逐批条目与
> [`docs/AGENT_OSS_GAP_ROADMAP_20261006.md`](AGENT_OSS_GAP_ROADMAP_20261006.md) 实施状态表为准；
> 未完成事项见 [`bianque-pending.md`](../bianque-pending.md)。

---

## 〇、定位与全景

扁鹊是「单二进制 AI 运维平台」：Hertz HTTP 服务 + 内嵌 React 控制台 + 自研编排引擎（scheduler）
+ LLM 专家（runner，ReAct）+ MCP 工具面（bianque-tools 子进程）+ SQLite/PG 双存储。

核心设计信条贯穿全库：

> **编排是代码（确定性），专家是 LLM（ReAct），执行是审批后的确定性执行器。**
> 三者在 `protocol.Report` 这一个消息契约上会合。

```
┌─ 控制台 web/（React18 + zustand；-tags embedded_console 时 embed 进二进制）
│    REST /api/v1（信封 {code,data,message}）      SSE：fetch 流式 + after 游标
▼
handler 层 biz/handler/bianque
    （hz 生成签名 + 手写方法体；common.go Deps 注入、views.go nil 归一）
▼
service 层（session / approval / expert / credential / automation / overview / inventory…）
    │ 职责：状态机条件迁移 + 事件落库扇出 + SetXxx 钩子注入（依赖反转）
┌─────────┴──────────────┬─────────────────────────────┐
▼                        ▼                             ▼
repo 层                  eventbus                      engine/
  GORM，SQLite|PG 同构      pub = logredact 脱敏            scheduler/（编排心脏）
  条件 UPDATE = 互斥        → 落 bq_event 拿自增 ID          runner/（LLM ReAct）
  唯一约束 = winner 裁定    → Bus 广播 → SSE/NATS/metrics    executors/（确定性执行）
                                                            │
                          ┌─────────────────────────────────┤
                          ▼                ▼                 ▼
                   agents/（可插拔       llm/（ModelRouter/   mcpclient/（stdio 拉起
                   专家包 experts/ 目录   mock/failover/      bianque-tools；工具池
                   + go:embed seed）     用量/路由）          装饰链在 runner）
外部仓库：
  agentkit v0.10.3 —— 版本化引入（非 replace），Agent 内核原语库（clarify/router/skill/
                      pack/mcp/policy/logredact/agentrun/progress/worker/lineage/obsx…）
  bianque-tools  —— 本仓 tools/ 子树（同模块零 replace）；MCP 工具面（catalog 9 server /
                      56 工具）；bianque 直接 import 其 result 契约类型，键名漂移编译期暴露
```

---

## 一、启动装配：`runApp` 的线性装配链

`main.go:175-841` 是一条**严格线性的显式装配**，每步依赖前一步，顺序本身就是架构文档：

1. **OTel**（main.go:180 `obs.InitOTel`）：`otel.enable=false` 或 endpoint 空装 noop
   TracerProvider——span 代码路径恒走、零开销；失败降级 noop 不阻断启动。
2. **存储**（main.go:191-197）：`repo.Open` + `repo.Migrate`。`internal/repo/open.go:21` 按
   `storage.mode` 开 SQLite（glebarez 纯 Go 驱动，WAL + busy_timeout=5000 + foreign_keys）或
   PostgreSQL，双方言同构；`Migrate`（open.go:40）AutoMigrate 全部表，杜绝两份 DDL 漂移。
3. **凭证平面**（main.go:204-224）：`credentials.NewRegistry` → `LoadMasterKey`（env 优先，
   否则 `<dataDir>/credentials.key` 0600，缺则生成；O_EXCL + 短退避回读解决双副本共享 data
   同时首启的密钥竞态，crypto.go:22-84）→ `NewStore` / `NewStager`。
4. **专家包**（main.go:226-264）：`seedExperts` 种子落盘（go:embed `internal/agents/seed`，
   **只补缺绝不覆盖**；`--init-experts` 强制对非空目录补缺）→ `skills.LoadFromFS` →
   `agents.LoadExperts(os.DirFS(experts/))`（任何硬校验失败整体报错 fail-fast，旧快照不受影响）
   → DB 启停 toggle 合入 → `snapStore.Store(&agents.Snapshot{...})`（热替换唯一写点，
   读侧 atomic 无锁）。
5. **引擎**：
   - `dispatch.NewGuard`（:276，权限即拓扑）；
   - `llm.NewModelRouter`（:278；`BQ_LLM_MOCK=1` 或 API key 空 → 全链 mock，router.go:38）；
   - 凭证 pack 类型 boot 首扫（:288，**必须先于 MCP 装配**）；
   - MCP Pool（:292-339：conf 凭证引用 fail-fast → `credStager.Stage` 物化密钥落盘 →
     `mcpclient.BuildServerConfig` → `agentkitmcp.NewPool`）；
   - `eventbus.New`（:343，进程内实时扇出；持久化在发布点落库）；
   - `pool.OnError` 审计接线（:348，建连失败不再静默）；
   - builtin 工具（:361-386：script_validate / rag.Local 知识库 / SearXNG websearch）；
   - `policy.LoadOverrides` + `policy.NewGate`（:391-399，操作审计门，阈值只降不升、解析失败
     fail-fast）；
   - `runner.NewRunner` 链式装配（WithSkills / WithBuiltinRegistry / WithBudgetConf /
    WithOutputMasking / WithGuardEnabled）；
   - `scheduler.NewIntentRouter`（:408）。
6. **事件外发与服务层**：NATS 可选连接（:417-430）→ `ApprovalSvc` + Notifier/FastTrack
   （:432-441）→ `scheduler.New(Deps{...})`（:460-471）→ `rnr.WithAudit`（:477，审计门挂接
   Runner）。
7. **插拔与资产**：`LineageHub`（:481）→ `ExpertSvc.SetRebuild` 热替换钩子（:494-513：重建
   Guard/Runner/Intent 后 `sched.Swap` 原子换 Deps）→ `InventorySvc`（:516）→ 可观测 callbacks
   `InitCallbacks`（:527，UsageHandler + obsx TracingHandler）。
8. **集群**（:537-551）：仅 `mode: cluster` 建 `PGLeaseStore` + `LeaderElector`（10s TTL、
   3s 心跳），`isLeader` 注入 Dispatcher；standalone 恒 true。
9. **认证与会话**：`bianqueauth.New`（:553）→ `SessionSvc`（:559）→ `Dispatcher`（:564）→
   `AutomationSvc` / `AlertSvc` + timertask 双后端（cluster=RedisBackend /
   standalone=LocalBackend，:569-589）。

**Server**（:592-625）：单 Hertz 实例承载 API/console/health/metrics 同端口。中间件链
（外→内）：Prometheus → TraceID → 统一响应信封 → AccessLog（ekit `DefaultMiddleware`，
SkipPaths=`/metrics /ping /health /console`）→ JWT（`bianqueauth.Middleware`）。
**hz 生成的 `biz/router/bianque/middleware.go` 全部返回 nil 弃用**——中间件链集中在 main 一处，
避免「生成代码里藏逻辑」。先 `bianquehandlers.Init(Deps{...})` 注入依赖、后
`GeneratedRegister(h)` 注册路由。

**优雅停机**：ekit `bootstrap.Run` 监听 SIGINT/SIGTERM；`App.AddResource` 注册的资源按逆序
释放（otel → credential-staging → nats → leader-elector → hertz.Shutdown → db → mcp-pool）；
`GoBackground` 承载 11 个后台循环（dispatcher / automation-timer / automation-watch /
identity-watch / pairing-watchdog / automation-sweep / approval-sweep / approval-recovery /
knowledge-flywheel / nats-mirror / metrics-writer），带 panic recovery 与 drain 超时。

---

## 二、入口层：路由、中间件与端点清单

### 2.1 分层与手写边界

- IDL（thrift，按域拆 12 文件 + common）→ `make idl-gen`（hz update 增量生成）：路由与 model
  一律生成物（`biz/router` / `biz/model/<域>`），**handler 方法体手写且 hz update 只增量追加
  不覆盖**（bianque_api.go:39-42 约定）。
- `common.go:18-38`：`Deps` 依赖注入容器 + 包级 `Init()`——生成文件只做参数绑定/接线，业务依赖
  全部由此取。
- `views.go:16-207`：内部 model → thrift 视图纯映射，核心职责是 **nil 数组归一空数组**，防
  thrift list 零值序列化为 null 炸前端 `.length`。
- 响应统一走 ekit `SuccessResp/ErrorResp/Fail`（`{code,data,message,trace_id}` 信封）；仅两个
  体直写例外：SSE（GetSessionEvents）与 Markdown 报告直出（GetCaseReport）。

### 2.2 认证（internal/auth）

HS256 JWT（golang-jwt/v4 + ekit mw 封装）。`Middleware()`（auth.go:68）：

- disabled 直接透传（兼容期，operator=anonymous）；enabled 时豁免前缀
  `/console /assets /health /ping /metrics /favicon.ico /api/v1/alerts/webhook`
  （webhook 自带 Bearer webhook_token 机器凭据；前缀匹配精确 + `pre+"/"` 防 `/consolefoo`
  误放行，auth.go:76）。
- 其余路径提取 `Authorization: Bearer` → `mw.JWTParse` → **无 exp claim 拒绝**（fail-closed，
  auth.go:92）→ sub 注入 `OperatorContextKey`。
- **消费纪律**：审批等处的 operator 一律取自 token 而非请求体——审计身份不可由调用方自报。
  dev 便利通道 `./bianque -mint <user>` 本地签发（main.go:139-155）。

### 2.3 端点清单（按域）

| 域 | 端点（方法 路径） | handler → 下游 |
|---|---|---|
| 会话 | GET/POST /api/v1/sessions | ListSessions / Create → `Sessions.Create`（落库 + pending_input，**不直起编排**） |
| | GET /sessions/:id；POST …/input | Get / InjectInput（takeover 覆写 or 排队追加，见 §4.6） |
| | GET …/events（SSE）；POST …/cancel | GetSessionEvents / Cancel（协作信号 + 原因型取消） |
| | POST …/distill；GET /cases/:id/report | Runbook.Distill（LLM 提炼 SKILL.md 草稿不落盘）/ Markdown 直出 |
| 审批 | GET /approvals[/:id]；POST …/decide | ApprovalSvc.List/Get/Decide（operator 取自 token；零行回 409；回查真实状态回包） |
| 专家包 | GET /experts；POST enabled/reload/skills | ExpertSvc.List/SetEnabled（ErrLocked→403）/Reload（校验失败 400 旧视图继续服务）/SetExpertSkills |
| 技能/MCP/血缘/插件 | GET-POST /skills、/mcp、/lineage、/plugins | InventorySvc（LineageHub 为 used_by/granted_by 单一事实源） |
| 凭证 | /credential-types、/credentials CRUD + test/resync/enabled、/audit | CredentialSvc（薄壳，加密存储在 internal/credentials；错误映射 404/409/400） |
| 自动化 | /automations CRUD + trigger + /runs + /preview | AutomationSvc（TriggerNow 建会话走 SessionSvc.Create 全链） |
| 其他 | GET /overview；POST /alerts/webhook；GET /hosts/probe | Overview.Aggregate（DB 面失败上抛、资产面单面降级）/ AlertSvc.Authorize（常量时间比对，未配置 403）/ ask-ops probe 转发 |

---

## 三、核心调用链：一条用户消息的完整生命周期

```
HTTP POST /api/v1/sessions
 └ SessionSvc.Create (internal/service/session_svc.go:124)
    校验 entry/host/expert_slug/policy_mode → 落库 status=created + pending_input=input
    → sched.PublishUserInput (dialogue.go:91) 发 user_input 事件（时间线 + 下一轮历史数据源）
    【注意：创建不直起编排——worker 拉起语义】
 └ Dispatcher.Loop (dispatcher.go:35)：leader 每 300ms 轮询
    repo.ClaimPendingSessions (repo.go:470) 认领 → go sched.HandleTask(ctx,&sess,input)

HandleTask (internal/engine/scheduler/scheduler.go:219) ←——— 会话主循环
 ① recoverPanic defer（recovery.go:23）：panic 就地转 failed、进程存活
    （编排 panic 曾是 running 搁浅会话的产生源）
 ② ClearSessionPendingInput → created→running 条件迁移认领（scheduler.go:231-241）
    零行=他方已处理，直接退出且不产出任何环节【防双跑第一闸】
 ③ 注册取消句柄 s.cancels[sid]（scheduler.go:244）——认领成功后才注册
    （先注册会被败者 delete 的并发 bug 已在注释留档）
 ④ dialogueHistory（dialogue.go:26）：近 8 条用户输入（各截 300 字）+ 上轮 FinalReport
   （截 1600 字）组装 flowInput；【只喂 LLM 面】确定性词表仍匹配本轮原始输入
    （防历史里的「执行/检查」误判本轮路由）
 ⑤ llm.WithAttribution 会话级用量归因（scheduler.go:265）
 ⑥ 澄清衔接分支（scheduler.go:277-344）：entry=healthcheck 直通 /
    @term: 挂起 / @done: 抑制 / 消歧关键词 ResolveClarify（含序数指代）/ 正常 classifyFor
 ⑦ 意图管线（§4 详述）→ SetSessionPendingClarify → maybeTermClarify 标准化反问
    → updatePinned 粘性锚点回写（scheduler.go:611）→ intent_routed 事件（含决策树 Trace）
 ⑧ standardNote「【症状标准化】」补充段追加进 flowInput（normalize.go:82），全链下发
 ⑨ switch 决策走编排（scheduler.go:404-462）：
      clarify     → 反问报告收尾（不派发）
      healthcheck → healthcheckFlow (flows.go:368)：确定性管道不经路由，零 findings 静默
                    succeeded（无事不扰）
      fault       → faultChain (flows.go:31)：并行 4 路专项诊断 → Aggregate → 日志时间线
                    → 根因 → runVerdictJudge (judge.go:272) → planAndApprove → mergeJudge 终报
      patrol      → patrolFlow (flows.go:164)：trimPatrolDomains 按症状词裁剪域（防单域问题
                    全身体检烧 token）→ A1 analyzer_first（flows.go:222：sysprobe
                    run_analyzers 确定性采集，零 findings 直出零 LLM；有 findings 只对涉事域
                    fanout 解释）/ 回落全量扇出 → Aggregate → judge
      包链        → runPackChain (flows.go:497)：包声明链线性只读步骤 + 失败降级占位不阻塞
      self        → websearch / simpleAgentFlow (flows.go:22)
      其余        → simpleAgentFlow 单专家直派
 ⑩ 每个 agent 环节 runAgentStep (steps.go:55)（§5 详述）
 ⑪ 治理闭环 planAndApprove (plan.go:23)（§6 详述）
 ⑫ 收尾段（scheduler.go:500-581，detached ctx）：
      ErrSteered → finalizeSteered（机械拼接已完成环节摘要，不调 LLM）→ 回 created 续跑
      queuedInput 非空 → running→created 自动续跑（dispatcher 以排队消息开新一轮）
      ErrUserCancelled → cancelled；正常 → succeeded（扫到 failed 环节则 needs_review）
      + session_finished 事件
```

**事件出口（全程每一步）**：`pub`（scheduler.go:152）= logredact 脱敏 → `repo.InsertEvent` 落
`bq_event` 拿自增 ID → `Bus.Broadcast`。落库失败响亮告警并放弃广播——**宁少一帧不出伪造游标**。

### 3.1 贯穿不变式

- **防双跑三层**：条件迁移认领（零行即败者）/ `(automation_id, fire_ts)` 唯一约束裁定唯一
  winner / 自动化锚点校验（`NextRunAt == fire_ts` 才放行）。
- **副作用零重复三层**：agentrun 重试守卫（`IsMutatingTool` 动词段判定）→ runner 协议校验
  重试前查 `tracker.Called()`（首轮已调变更类工具则拒绝整体重跑，runner.go:215-224）→
  执行面审批 token 一次性核销。
- **取消竞态三检查点**：HandleTask 尾部三个 ErrSteered 检查（错误路径 scheduler.go:465、
  成功收尾前 :509、终态写后 :527/:557）——注释明说「取消信号可能落在多次 DB RTT 窗口内」。
  终态写走 detached ctx 防「取消窗口 0 行」。

---

## 四、意图识别与输入标准化：确定性优先的仲裁哲学

intent.go 是全系统认知复杂度最高的模块。设计原则一句话：
**能用确定性解决的绝不赌语义面；LLM 只在词表够不着的语义空间补位；词表在严格更高优先级时可以翻案。**

### 4.1 决策链顺序（classifyAll，intent.go:276）

1. **治理硬规则** `classifyHard`（intent.go:376）：处置/执行词外置 `_shared/hard_rules.yaml`
   （缺文件落内置基座 routing.go:75-90），确定性命中**不咨询 LLM**；带否定守门（「不要执行」）
   与非处置构式守门（「怎么执行」）。
2. **消歧层** `classifyDisambig`（intent.go:799）：二阶关键词 + context 交集，`*` 兜底；可产出
   带 `Options[]` 的 clarify 反问（前端出快捷应答按钮）。下一轮 `ResolveClarify`（intent.go:749）
   同关键词逐支匹配，**序数指代**（「第一个」「第2个」）经 agentkit `clarifykit.OrdinalIndex`
   直取；未命中（换话题）清挂起走正常分类。
3. **P0 红线守门** `classifyP0Layer`（intent.go:456）：安全域词表**先于 LLM**——「红线域不赌
   语义面」。粘性链中 P0 更靠前（先于消歧，intent.go:284-292，守门更早更严）。
4. **选路尾段** `classifyTail`（intent.go:483）：LLM 语义选路（agentkit router，候选面与词表
   同源生成 `buildRoutes` intent.go:199-223；60s 超时；history 只进 LLM 面）→ P1-P6 关键词层
   → P6 症状兜底 → 降级 self。
5. **分歧仲裁**（`closeLLMWin` intent.go:625 + `arbitrate` intent.go:719）：LLM 胜出但词表命中
   **严格更高优先级**目标 → 词表翻案；同级信 LLM。被抢跑分支全量进 Trace（TraceNode
   intent.go:52），随 intent_routed 事件渲染成决策树。

### 4.2 输入标准化层（normalize.go）

三条不变式（文件头）：**原始输入永不改写；词表治本 LLM 只补齐；归一与路由解耦。**

- 载体是 `standard_symptom` 槽（值 `dimension[:refined]`），`attachStandard`（intent.go:308）
  是两个分类入口的唯一出海口，词表归一命中不可被 LLM 推翻。
- **@term 反问状态机**：词表槽 + vague 词条 + 有模板 + 走向故障链/方案意图 + 无显式路由词
  （`HasExplicitRouteWord` intent.go:666 守卫——用户点名「巡检」时模糊词是分析对象而非求助
  症状）全满足 → 决策原地改写为 clarify 反问，挂起值带 `@term:词条|原路由|wantPlan` 前缀
  （normalize.go:20-23）。下一轮 `resolveTermAnswer`（normalize.go:140）消解，
  `restoreTermDecisionPoint`（normalize.go:229）把被中断的原决策点带回；`@done:` 抑制态防
  隔轮反问奇偶循环（scheduler.go:305-315）。
- **后置否定**：「负载不高/磁盘不满」不让归一词表产出反向槽位——`normalizeTerms` 用
  agentkit `routerkit.KeywordPostNegated` 守门（normalize.go:28-44）；前置否定由
  `KeywordHit` 自带。
- 归一结果经 `standardNote` 渲染成「【症状标准化】」段追加进 flowInput，全链可见。

### 4.3 槽位化（slots.go）

意图 = 选路目标 + 正交槽位：`plan`（方案意图，`wantPlanScan` intent.go:364 全表扫描防被路由词
抢跑）、`action`（clarify）、`standard_symptom`。词表槽位不可被 LLM 推翻；`Decision.WantPlan/
Action` 是槽位投影字段，消费者零改动。

### 4.4 粘性会话（expert pinned session）

- 会话身份：`bq_session.pinned_expert`（model/models.go:25），创建时经 `ValidateExpertSlug`
  （session_svc.go:95：须已注册、非 stub、未被插拔停用）写入。
- 粘性路由 `ClassifyPinned`（intent.go:265）：硬规则 → P0 → `classifyPinnedLayer`（intent.go:335，
  绑定专家被禁降级全量链）；命中**其他专家**的 route_keywords → 粘性失效出域接全量链
  （want_plan 词/泛症状不作判据）；否则直派零选路调用。
- 锚点回写 `updatePinned`（scheduler.go:611）每轮统一裁决：真专家绑定、self/websearch 清空、
  clarify 轮不动；失败仅告警（锚点是优化不丢功能）。
- **cron 绑定执行者**：自动化规则 `ExpertSlug` 到点经 `fireSession`（automation_runner.go:274）
  传入 SessionSvc.Create 落同一列；绑定专家已停用 → 降级自动路由不 fail 整拍。

### 4.5 正确性兜底

三层匹配的全部数据约束在启动期校验矩阵（routing.go:198-210 九条）：悬空目标、调度可达
（目标必须在 layer=primary 的 allow 边内）、P0-P5 禁路由 stub、P0-P5 关键词跨条目重叠必须有
同名消歧规则、每条消歧规则必须含 `*` 兜底、P0-P4 每级有覆盖、route_group 合法、P6 禁裸泛词、
`context_from_symptoms` 派生源在表。另加：P0 条目必须 `pluggable:false`、LLM 路由名唯一。
**改动词表/路由数据必须跑 e2e 全量**——这套矩阵是复杂度热点的救命稻草。

---

## 五、执行引擎：三条路径与装饰链正确性

### 5.1 LLM 面（runner.go:140 `Runner.Run`）

```
runAgentStep (steps.go:55)
 │ 插拔兜底闸(steps.go:66) → CreateStep → Guard.Assert 权限拓扑(steps.go:93)
 │ created→running 迁移 → step_started → host 硬约束注入(steps.go:115)
 │ runCtx = ctx + abortCancel(身份守卫 abort_step) + StepTimeout(steps.go:142-148)
 ▼
Runner.Run (runner.go:140)
 │ 1. ctx 归因：obsx.WithStage → llm.WithAttribution(session/case/step/agent/model)
 │    → llm.WithCallCounter（iteration 轮次计数）
 │ 2. assemble(274)：系统 = 专家prompt + defensePrompt + static技能全文 + on_demand 清单
 │    query = 目标机/案例/委派指令/上游产物 JSON（数据非指令）
 │ 3. toolsFor(354)：def.Tools 白名单 → mcpDisabled 过滤(严禁回写共享 def)
 │    → pool.Tools → 每个工具就地包四层装饰(389-408)：
 │      [内→外] WithIdentityGate → WithTimeoutFor → WithAuditGate → WithOutputBudget
 │    + use_skill 工具(skill.AsSkillTool) + 内建工具 applyGuard
 │ 4. agentrun.RunWithEventsAndRetry ← agentkit（eino ADK ChatModelAgent ReAct 循环）
 │    Generate → 有 tool_calls → 发 EventToolCall(原生 CallID) → ToolsNode 并行执行
 │    → EventToolResult → 结果回喂再推理；无 tool_calls → 最终答复
 │    MaxIterations 耗尽未出口 → 报错
 │ 5. parseAndValidate(246)：ParseReport（宽容解析）→ Validate（白名单硬闸）
 │    approval_subject 铁律：有可执行动作必须 pending_approval + requires_approval
 │ 6. 成功 → restoredReport 掩码令牌回填；失败 → 重试守卫（tracker.Called()=true 则拒绝
 │    整体重跑，否则回喂失败原因重试 1 次）
 ▼
回到 runAgentStep：OnEvent 回调发 reasoning/text/tool_call/tool_result 事件
 │ toolPairer 配对短 ID t1..（原生 CallID 直配优先、按名 FIFO 兜底，helpers.go:21）
 │ → OTel span(observe.go) → step_finished/report_validated
 ▼ 失败 → degradedReport 降级占位（不编造、不阻塞聚合）
```

**装饰链顺序是正确性约束**（runner.go:389-408，不可换）：
`identity`（最内——checksum 校验依赖未被截断/掩码的原始输出）→ `timeout`（单工具 120s 缺省，
防 stdio server 串行无请求级超时冻结整个 agent）→ `audit` → `budget/redact`（最外——看返回给
LLM 的最终输出）。

**身份守卫**（runner/identity.go）：只对 `use_skill` 生效，其余工具零成本透传。校验锚点是
use_skill 出参自证字段（name/requested/checksum）。违规两级：`name_mismatch`（说 A 得 B，含
别名归一化）→ fail_call；`checksum_mismatch`（名字对但内容与技能库 sha256 前 16 位不符）且
`identity_guard.on_checksum_mismatch=abort_step` → 整环中断 + `tool_identity_violation` 事件
+ IM 推送。污染内容不进模型上下文。旧契约出参无自证字段时透传不拦（版本兼容）。

**step_timeout**（steps.go:233-236）：Deps.StepTimeout（默认 15m）到点强制收敛，把
DeadlineExceeded 转成明确话术——堵住「事件不断产生就永不判死」的挂起。

### 5.2 确定性执行面（executors/）

- **RealRun**（realrun.go:116-191）：逐步骤调 `shell_execute`，**步骤文本已审批固化，不经 LLM
  再生成**。`stepExecutable`（:17-23）fail-fast 拒绝 JSON/【…】条目形态（防 "exit=0 假成功"）；
  成败以 `success/exit_code` 结构化字段为准，解析不出按失败收口（宁可误报失败不做假成功）；
  evidence 的 cmd/exit 段永不截断（截断会破坏 VerifyReport 前缀配对）。shellResult 契约类型
  直接 import bianque-tools `result` 包——键名漂移编译期暴露。
- **VerifyReport**（dryrun.go:64-144）：**步骤级核验**——按 RealRun 留痕 `cmd="…" exit=<码>`
  前缀精确配对，任一步骤缺留痕/非零退出即未通过，绝不以「留痕非空」整体放行；**前后快照**
  （`collectSnapshot` steps.go:275-290，执行前后各采一次 ask-ops 性能快照）转证据条目；
  `applyLoadWatch`（:154-167）是唯一指标级自动判定（处置后 1min load 翻倍且涨幅>1 → 置信降
  medium + 跟进提示，只降级不翻转成功）。验证低置信 → 环节落 failed + 会话 needs_review。
- **DryRun**（dryrun.go:21-52）：不真实执行，逐步骤发 `execution_dryrun` warn 留痕；Pool 缺失
  降级路径先显式发 `execution_degraded` 事件（plan.go:231）——降级必须可观测。
- **黑名单**（blacklist.go）：灾难命令正则词表（rm -rf 根目录、mkfs、fork bomb、关机重启——
  动词段锚定防误伤 last reboot 等）。**生效点在提审前**（plan.go:42，白费审批的拦截不做）；
  bianque-tools 执行侧 safety 门是第二层。

### 5.3 只读直调

`Runner.InvokeTool`（runner.go:441-474）：编排面不经 LLM 直调只读 MCP 工具（A1 巡检分析器
flows.go:257、健康检查 flows.go:412 均调 `run_analyzers`），复用与采集面同一装饰链
（超时+审计门），只读白名单 `schedulerReadonlyTools`（runner.go:477）。

### 5.4 报告协议（protocol/）——「宽容留给格式，拦截留给白名单」

- 解析五级修复通道（report_repair.go）：栅栏剥离 → `reportKeyRe` 快速判定 → 标量归一 →
  `repairJSON`（非法转义/尾逗号/全角结构符/未闭合括号）→ `extractJSONObject`（抽散文包裹的
  JSON）→ 字段级 `walkNormalize`（decision 同义词表、scope 非 in/out→in、steps 非空而
  action=none 矛盾→tune 等）。
- 校验硬闸（report_validate.go）：confidence/decision/scope 白名单、**执行类动作缺
  requires_approval 拦截**、steps 非命令形态拦截；warn 级放行留痕（snippet>200、缺数据点
  启发式）。
- charts（report_types.go:133）：type 漂移归一（donut→pie、column→bar、缺失按数据形态推断）、
  数值剥 % 解析——**畸形只损失该图表本身，绝不影响整份报告解析**。
- 渲染 `Render`（report_render.go:10）：报告 → Markdown（结论→证据→影响→方案带
  ⏸/✅/❌ 决策图标→风险回退→置信/合议裁决），控制台与 final_report 事件同一出口。

---

## 六、治理闭环：审批、四模式权限门与操作审计

`planAndApprove`（plan.go:23）是「方案 → 人审 → 执行 → 验证」的闭环：

1. **方案**：heal-plan 产出；驳回修订 ≤2 次，`HasSamePlanHash` 防原样重提（plan.go:52）。
2. **提审前拦截**：黑名单 ScreenSteps（plan.go:42）；空 host 拒绝执行类方案（plan.go:48，防
   命令静默落服务本机）；change-control 独立风险评估**只升不降**（plan.go:59-67）。
3. **审批环节**：step `running→waiting_approval` + 会话同步迁 waiting_approval（plan.go:80-93）
   → `Gate.Submit`。
4. **策略门裁决**（agentkit/policy，本仓 `internal/engine/policy` 薄转发）：四模式
   `confirm|auto|plan|full`，裁决 `auto|need_human|deny|plan_only`。分层：例外规则（首个命中
   即胜，灰区可挂 Arbiter，失败/非法一律 fail-safe 升人审）→ 模式×风险矩阵 → 兜底 need_human。
   红线硬编码：**采集面变异工具任何模式恒 deny**。策略外置 `experts/_shared/operation_policy.yaml`
   （阈值 clamp 只降不升、解析失败 fail-fast）。
5. **操作审计门三插点**：
   - `plan_submit`（方案提审，plan.go:98-109）：裁决 + 发 `operation_audited` 事件；
     `VerdictAuto`（auto/full 矩阵放行）→ `Gate.DecideSystem` **系统代批**
     （decided_by=system_policy，签发 token、发事件、通知，与人工决策同一语义；L4 风险与
     过期单防御性拒绝；代批竞态未落如实回退人工）。
   - `execute_step`（已批准步骤执行复读，plan.go:209-217）：`WithAuditGate` 装饰 shell_execute。
   - `tool_call`（LLM 采集面逐次，runner toolsFor:397-403）：deny 即返回错误，agent 自行降级
     不中断环节。
6. **等待与分支**：`AwaitDecision` 阻塞（plan.go:111）→ approved：plan 模式 `finalizePlanOnly`
   （**批准后不执行**，plan.go:287）/ 其余 `executeAndVerify`（plan.go:161：Guard 拓扑断言 →
   token 一次性核销 → 前后快照 → RealRun/DryRun → VerifyReport）；rejected：修订重提；expired：
   deny by default。

审批安全语义（approval_svc.go）：decide token 为 HMAC+sha256（`signToken`:101），明文只在响应
与引擎内存；`ConsumeToken`:325 一次性核销；`SweepExpired`:342 兜底过期；决策零行回 409 并
回查真实状态回包（二次确认语义）。

**合议层（judge.go）与治理的关系**：结论合议无执行权限——`mergeJudge`（judge.go:228）硬边界，
recommendation 只来自 orig，合议自产建议视为越权丢弃；唯一「牙齿」是 `judgeBlocksAutoExec`
（judge.go:135）：合议 reject 了含执行建议的报告 → 阻断自动进方案；dispute 仅钳置信度。
校准 `applyCalibration`（judge.go:170）：基线 adopt 最低、上调至多一级且仅限诚实信号、超限钳回。
任何失败 fail-open 返回 nil（合议是增强不是依赖）。

---

## 七、专家包体系：可插拔设计

### 7.1 加载与授权（internal/agents/packs.go）

`LoadExperts(fsys, maxDepth)`（packs.go:132）：experts 根目录 FS → 全量校验 →
(Registry, RoutingTable, PackMeta[], ChainDef{}, warnings)。任何硬校验失败整体报错（fail-fast，
旧快照继续服务）。

三条授权机制：

- **注册即授权**：`autoGrantPrimary`（packs.go:609-622）把全部路由条目 slug 自动并入
  layer=primary 主调度器的 `dispatch_allow`——包作者登记即获得权限边，零平台文件改动。
- **合议链顶自动授权**：`autoGrantVerdictJudge`（packs.go:628-642）。
- **引用闭包锁**：`closureLock`（packs.go:644-661）校验六个平台执行链必需成员
  （fault-diagnosis/heal-plan/heal-execute/change-control/post-verify/ask-ops），缺失=启动失败；
  存在但未显式 `pluggable:false` 则自动锁定+警告——**可插拔性与治理铁律分层**。

包结构契约：`pack.yaml`（api_version 门 + requires_credentials）、`chain.yaml`（slug 须
`workflow/` 前缀、禁 P0、步骤只能叶子专家）、`analyzers.yaml`（A1 确定性巡检检查器组）、
专家子目录（agent.yaml 路由段同文件 + prompt.md + skills/）；`_shared/` 平台级 def 与
hard_rules/term_map/operation_policy。跨包冲突分层判定：route_keywords 同优先级重复=失败、
跨层=警告；消歧 keyword 跨包重复直接失败。

### 7.2 热替换通路

- **文件管定义、DB 管状态**：专家/技能/MCP/凭证类型「是什么」全在 experts/ 包 FS（声明式
  YAML + prompt/SKILL.md 资产），启停/挂摘/禁用等运行状态在 DB（bq_expert_toggle 等），重建
  视图时以 DB 为准（`buildNextLocked` expert_svc.go:370-405）。
- **快照整体原子换**：`SnapshotStore`（snapshot.go，atomic.Pointer 读无锁、换整体原子；nil
  字段继承旧快照防静默丢失）；llmFace（intent.go:113-129，SwapPlug 重建 LLM 路由面失败回滚
  旧面）、Plugboard 同模式。reload 失败旧视图继续服务；运行中会话拿旧快照跑完、新意图用新
  快照。
- **reload 链**（expert_svc.go:223-325）：`os.DirFS` 重扫 → LoadExperts → skills → pack
  manifest → 弃用窗口到期仍被引用 fail-fast → 技能版本区间校验 → 包依赖校验 → 凭证 pack 面
  热替换与前提检查 → 漂移 toggle 清理 → DiffLineage → commitLocked（Store + rebuild 钩子）。
  rebuild 钩子（main.go:494-513）重建 Guard/Runner/Intent 后 `sched.Swap` 整体换引擎。
  单写者语义：SetEnabled/SetExpertSkills/Reload 共用 mu 串行。
- **四闸门纵深**（被禁专家在各层被拦截）：① LLM 候选面重建（被禁 route_desc 不进 LLM 面）
  ② 消歧分支跳过落 `*` 兜底 ③ 扇出剔除+报告标注 ④ runAgentStep 最后防线（统一拦截，
  dispatch_denied 留痕）。另有链入口闸门（scheduler.go:431-434）与粘性停用降级全量链。

### 7.3 seed 与运行时的关系

运行时真正加载的是工作树根 `experts/`（conf `Experts.Dir` 缺省 `./experts`）；
`internal/agents/seed/` 是 go:embed 的**种子模板**（registry.go:16），启动落盘只补缺、绝不覆盖
用户改过的包。`cmd/pack-lint` 是离线静态校验器，与 reload 同一资产矩阵；无 experts/ 目录回退
校验内嵌 seed（CI 确定性）。**go:embed 变更须重编译重启**。

---

## 八、支撑平面

### 8.1 事件面：单源双写 + 单调游标

- **单一发布点** `pub`（scheduler.go:152）：logredact 脱敏 → `repo.InsertEvent` 落 `bq_event`
  拿自增 ID → `Bus.Broadcast`。**bq_event 自增主键是 SSE 游标、NATS 顺序、回放分页的唯一
  单调空间**（跨重启/跨副本成立）；落库失败宁少一帧不伪造游标。
- `Bus` 包装 agentkit `progress.Bus[Event]`：非阻塞广播、每订阅者 64 缓冲、满即丢并计
  `Dropped`（有损是声明设计，metrics `bianque_eventbus_dropped_total` 30s 采样）。
- **SSE 通路**（bianque_api.go GetSessionEvents）：**先建立实时订阅、再回放历史**（`after`
  游标补窗口）→ 实时低延迟推送 + 1s PG 轮询兜底（跨副本事件只落 PG）+ 15s keepalive；
  回放每批 500 条（repo.ListEvents）。旁路消费者：watchdog、NATS mirror、metrics-writer、
  automation-watch（FR-11/12）、IM 推送。

### 8.2 凭证平面（internal/credentials）

四件套：类型声明（Registry）、实例存储（Store）、信封加密（MasterKey）、注入物化（Stager）。

- **加密**：AES-256-GCM 信封，AAD 绑定 `typ+name` 防换名粘贴密文；Fingerprint SHA256 前 12 位。
  MasterKey env 优先，否则 dataDir 文件（O_EXCL 解决双副本首启竞态）。
- **类型契约**：`credential.bianque.io/v1` YAML；字段 kind 词表；连通性测试二选一（MCP 工具
  委托或 HTTP 探测）；注入声明 YAML 只写「什么」、内建 renderer 实现「怎么」（目前 ssh-host
  渲染 OpenSSH Host 块）。Registry 双面：内建 `defs/`（go:embed 五类型，内建优先不可覆盖）+
  pack 分发面随 experts reload 热替换。
- **物化（Stager.Stage，stage.go:63-276）**：refs 解析 → `credential_ref` 递归展开（深度≤3）→
  按依赖序落盘（`writeConfined` 逃逸拦截 + tmp+rename 原子写）→ env 组装（base 条目零实例也
  注入，防 agentkit 懒拉起烘焙时序 bug）→「写-后-剪」清理陈旧文件。staging 根
  `<data>/run/credentials/<instance_id>` 双副本互不践踏；`RestageBindings` 对运行进程生效。
- **轮换**（cmd/cred-rotate）：`BQ_CREDENTIAL_KEY_NEW` 提供新钥，逐行「旧钥解密→新钥重封」，
  失败行计数跳过不中断、保留旧密文可重跑收敛；换钥后重启前必须把新钥配进环境。
- 消费归因：`EmitUsed` 会话级 per-use 审计事件；MCP 配置凭证引用 fail-fast 校验类型已声明。

### 8.3 自动化子系统

- **数据模型**：`bq_automation`（NextRunAt 冗余锚点）+ `bq_automation_run`
  （`(automation_id, fire_ts)` 唯一约束 = 防双跑最终裁定）。
- **规则面**（automation_svc.go）：cron 校验必须存在未来触发点（否则规则会静默休眠）；
  `Create` 首拍预约失败回滚建规；`Update` 仅触发面变更才重算锚点/复活 completed；`TriggerNow`
  手动触发 fire_ts 取负时刻占位（与排期拍唯一键空间分离）。**到点动作 = 复用 SessionSvc.Create
  全链**——自动化没有绕过审批的通道（治理零旁路）。
- **调度面**（automation_runner.go）——链式续约 + 扫描兜底 + 三重防双跑：
  每条 active 规则恒有一条「下一拍」预约，到点 HandleFire 后算再下一拍再预约（ekit TimerTask
  无 Remove，生命周期变更收敛为「到点校验后不再续约」）；任务 JSON 字节级一致使 Redis ZAdd
  天然去重；run 表唯一约束裁定唯一 winner；**锚点校验**（只放行 `NextRunAt == fire_ts` 的当前
  锚点拍，改期后旧在途任务在此死亡，不校验会双链续约成环）；落败方 takeoverRun 分流
  （可重试 / crash 接管 / 终态吞没且锚点未动走补偿续约防自锁停摆）；`SweepDue` 每分钟扫描兜底
  补住预约丢失的一切窗口。
- **双后端**：standalone=LocalBackend（内存定时器，重启靠 ArmAll re-arm）/ cluster=RedisBackend
  （ZSet 分片 + Lua 原子 claim 多副本单触发）。
- **FR-11 对话式建议**：不是 API 而是**事件订阅**——automation-watch 订阅 `session_finished`，
  先走 FR-12 失败/needs_review IM 通知；succeeded 的 patrol 会话走 `MaybeSuggestAutomation`
  （三条件：patrol+succeeded、本会话未建议过、无同质启用中规则）→ `automation_suggested`
  事件带规则草稿（含 pinned 专家），前端渲染建议卡，用户确认才建规。

### 8.4 技能与知识

- **技能**（internal/skills 是 agentkit/skill 薄别名层）：SkillRef 版本化契约（semver 区间
  表达式，agents 包只做存在性校验、版本求解在 service 层）；**static 全文拼系统提示 /
  on_demand 只注入清单**（渐进披露），正文由 `use_skill` 工具按需取；页面挂摘覆盖经
  SkillsOverride。use_skill 是唯一身份守卫面。
- **知识库**：数据=仓库根 `knowledge/`（静态知识 + `cases/` 飞轮归档）；agentkit rag.Local
  TF-IDF 本机检索零外部依赖，注册为 platform/knowledge-base 的内置工具 search_knowledge。
  **知识飞轮**：会话 succeeded 后 FinalReport 归档 `knowledge/cases/<caseID>.md` + Rescan
  增量索引（main.go:716-746，可配开关）。
- **websearch 兜底**：`internal/search` Service 接口可插拔，缺省 SearXNG（零 API key）；
  P5 概念类配了检索走调研、未配置走引导话术降级。

### 8.5 可观测（internal/obs + internal/metrics）

**采集全部经事件订阅与 eino callbacks，引擎零侵入**（metrics.go 文件头注释）。

- token 用量：`UsageHandler`（internal/llm/obs.go:71-142）——OnEnd 只认带 RunInfo 的回调防
  eino 双计；记录单次调用真实五数字（prompt/cached/completion/reasoning/total）+ Iteration。
  出口 `PublishUsage`（usage.go:18）：先 `repo.AddSessionUsage` 累加会话汇总三列（列表页零成本
  展示），再发 `llm_usage` 事件（明细以事件流为准；前端两本账取 max）。计价走 agentkit PriceOf。
- 调用树：环节 span `agent.<slug>` 于 runAgentStep 入口开；tool_call span 声明点开、结果点
  收口补 `bq.call.actual/latency_ms/identity_verdict`；abort 时未收口 span 统一按错误收口。
  CallID 从 agentkit Event 原生透传 → toolPairer 短 ID `t1..` → 同时进事件 payload 与 span 属性。
- metrics 三域：会话/审批（事件驱动）、LLM（tokens/calls/failovers）、路由质量面
  （intent/clarify/分歧/仲裁/negation）+ 合议 + eventbus dropped。挂 `/metrics` 由 ekit 暴露。
- mock 模式补仿真 ReasoningContent（否则思维流空态）与模拟用量（chars/4）。

---

## 九、多副本与一致性设计

选主（PG lease，`internal/cluster/leasestore.go`：`INSERT ... ON CONFLICT DO UPDATE WHERE 过期
或本人持有` 原子 TryAcquire，Release 仅持有者本人）**只管一件事：dispatcher 会话认领**。
其余多副本正确性不靠选主、靠数据约束：

| 一致性问题 | 机制 |
|---|---|
| 会话双跑 | `ClaimPendingSessions` 认领 + `created→running` 条件迁移（零行=败者退出） |
| 自动化双跑 | 任务 JSON 字节级一致去重 → run 表 `(automation_id,fire_ts)` 唯一约束 → 锚点校验 |
| 审批竞态 | 决策/迁移条件 UPDATE，零行回 409 + 回查真实状态 |
| 恢复扫描竞态 | `RecoverApproved`/`RecoverInterrupted` 靠条件迁移（main.go:696-698 注释） |
| 凭证 staging 践踏 | `<data>/run/credentials/<instance_id>` 目录隔离 |
| MasterKey 双副本 | 全副本必须一致（缺失拒启）；首启竞态 O_EXCL + 退避回读 |
| 跨副本事件 | 只落 PG；SSE 靠 1s 轮询兜底读取 |
| 搁浅会话收敛 | `RecoverApproved`（waiting_approval：approved 未核销并行重入执行尾段；expired/cancelled/rejected deny by default；token 已核销不自动重跑）+ `RecoverInterrupted`（running 按事件静默判死：本副本/无主 10min、他副本 30min，收敛 failed 不做步骤级重放） |

双副本部署样例：`etc/config-cluster-a/b.yaml`——共享 PG DSN、Redis、NATS、approval secret、
BQ_CREDENTIAL_KEY，仅 port 与 instance_id 不同。

---

## 十、外部仓库边界

- **agentkit**（`~/my_project/lacus/agentkit`，v0.10.3，**版本化引入非 replace**）：Agent 内核
  原语库。bianque 消费最多的是 logredact/mcp/textutil/skill/pack，其次 router/clarify/
  agentrun/worker/obsx/llm/progress/policy/lineage/rag/dispatch。定位分工：**agentkit 供
  「Agent 内核原语」，bianque 供「运维域编排与产品面」**。词面调优（词表/路由/硬规则）是
  YAML 数据不发版。
- **bianque-tools**（本仓 `tools/` 子树，同 Go 模块——`tools/...` 导入零 replace）：
  MCP 工具面，单静态二进制子命令选 server；catalog 实际登记 9 个 Spec（a2a / ask-ops
  采集主力 / terminal-assistant 执行面带安全门+确认令牌 / security-assistant 只读采集 /
  script-assistant / upgrade-assessor / sysprobe（A1 确定性分析器）/ datasources（A5
  声明式数据源）/ knowledge-base），共 56 工具。工具出参为 **MCP 2025-06-18 双通道
  双写**（批次一百零八~一百一十一）：`structuredContent` 主通道 + `content[0].text`
  兼容镜像同字节（serverkit.Structured/StructuredRawResult 单源构造，
  `NewToolResultText` 禁用）；受审执行/会话管理等程序化消费工具声明 outputSchema
  （声明单源 serverkit 注册表，client 侧 protocol.ValidateStructured 校验、漂移只
  观测不阻断）。内层信封契约（`_ok/_err/_confirmation_required` + 裸错误 dict）在
  result 包，**bianque 解析端 import 同一类型，漂移=编译期暴露**；逐字节契约与
  outputSchema 登记权威源：`tools/docs/contracts/tool-envelope.md`。连接配置在 etc
  `mcp.servers.*.command`（stdio 子进程），子进程环境只给白名单（PATH/HOME 基础集 +
  声明条目，绝不继承全量 environ，agentkit pool.go）。健康探测 `/health` 的
  `mcp-tools` 项逐 server 跑 `bianque-tools selfcheck`（本地毫秒级、TTL 缓存 +
  inflight 合并）。
- **ekit**（v0.27.2）：自家基础库——bootstrap 优雅停机、mw（JWT/信封/访问日志）、timertask、
  stack、BizError 等。

---

## 十一、设计不变式总结（这套架构真正值钱的部分）

1. **确定性/LLM 二分**：编排与执行是代码，专家是 LLM；治理插点（黑名单、审计门、状态机、
   留痕验证）全在确定性路径上。
2. **单一事件源 + 单调游标**：bq_event 自增 ID 是 SSE/NATS/回放的唯一顺序空间。
3. **副作用零重复三层设防**：agentrun 重试守卫 → runner 协议重试守卫 → 执行 token 一次性核销。
4. **装饰链顺序即正确性**：identity 最内（checksum 依赖原始输出）→ timeout → audit →
   budget/redact 最外。
5. **文件管定义、DB 管状态**；重建视图以 DB 为准。
6. **快照读无锁、写整体原子换**（SnapshotStore/llmFace/Plugboard 三处 atomic.Pointer）。
7. **宽容解析 / 严格白名单二分**：格式上无限宽容（五级修复），语义上白名单硬闸
   （action/requires_approval）。
8. **治理闭环零旁路**：自动化到点动作也走 SessionSvc.Create 全链，不存在绕过审批的通道。
9. **降级路径显式化**：合议 fail-open、DryRun 显式 warn、Pool 缺失发 execution_degraded、
   noop tracer 零开销恒走——降级必须可观测。
10. **不信任单点**：防双跑三重、取消竞态三检查点、插拔四闸门、报告解析五级修复。

## 十二、张力点与风险（下一步演进的候选）

1. **HandleTask 阻塞模型的天花板**：每会话一个 goroutine，`AwaitDecision` 在审批处阻塞等待。
   换来直线式编排可读性，代价是并发受单机内存约束、副本故障靠 recovery 循环兜底（已有）。
   会话规模上量后第一个重构点：把「等待」改成「状态机暂停 + 事件驱动续跑」。
2. **intent 决策链是复杂度热点**：hard→消歧→P0→LLM→P1-P6→症状→self，再加粘性链变体、
   @term/@done 挂起态、仲裁翻案规则——正确性高度依赖启动期九条校验矩阵兜住。
   动词表/路由数据必须跑 e2e 全量。
3. **SSE 跨副本 1s 延迟窗**：进程内总线只覆盖本副本，跨副本事件靠 PG 轮询补。审批等待场景
   无感，双副本实时观感有损。
4. **SQLite 是 standalone 的舒适区也是上限**：WAL 单写者，写并发受限；repo 层条件 UPDATE 语义
   在 PG 上同样成立，迁 PG 是配置级切换。
5. **事件总线有损是声明设计**（64 缓冲满即丢）：过程类事件（reasoning/text）丢帧可接受，
   但依赖总线做语义触发的消费方（automation-watch 的 session_finished 建议/通知）实际依赖的
   是落库后的事件流（轮询/回放可补），新增消费方时须确认语义依赖的是哪一条通路。
