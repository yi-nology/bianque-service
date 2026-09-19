# 通用能力沉淀 agentkit v0.9.4 —— 设计与实施记录（2026-09-13）

> 状态：已实施并推送——failover/副作用守卫/词表内核/logredact 随 agentkit v0.9.4（2026-09-19 登记复核）

## 1. 背景与目标

bianque 与共享库 agentkit（`~/my_project/lacus/agentkit`）维持「应用 → 通用件」的沉淀节律（前例：v0.9.0/v0.9.2）。本轮任务：盘点 bianque 现有能力，识别**领域无关、可复用**的通用件，下沉 agentkit 并让 bianque 改为消费单一源。

收录判据（对齐 agentkit FRAMEWORK.md 设计原则）：

1. 生产中复制过两次的胶水/机制代码（本次：bianque 实现过、agentkit 缺位或存在分叉）；
2. 与运维领域概念（专家/巡检/领域包）零耦合，或耦合仅在外围装配；
3. 生产纪律内建优于可选（守卫/降级默认生效）；
4. 下沉成本与 API 抽象收益成比例（需要先造 TaskStore/Report 抽象的暂缓）。

## 2. 候选盘点结论（全量扫描）

**已沉（本批，§3）**：failover 装饰器、副作用感知重试守卫、中文词表匹配内核、logredact 增强规则、strutil（清账）。

**评估后暂缓**（绑 bianque 存储模型/审批策略，需先抽象接口）：

| 能力 | 位置 | 暂缓原因 |
|---|---|---|
| 澄清续跑状态机（ResolveClarify/序数指代/挂起词） | scheduler/intent.go | 挂起态存取绑 GORM Session 列；需先抽 `PendingStateStore` 接口；高价值，建议下批 |
| 可靠 SSE 事件流模式（订阅先行/回放/游标/轮询兜底） | biz/handler + scheduler pub | 帧协议已在 ekit/hertz/sse；模式可沉为 `EventStore` 接口族，ekit/agentkit 落点需拍板 |
| 恢复循环四件套（静默判死/宽限期/条件认领/deny-by-default） | scheduler/recovery.go | 与 ApprovalGate/审批核销治理策略缠最深；先沉规约不沉代码 |
| PublishUsage 汇总列+事件流双写、priceOf 前缀定价 | scheduler/usage.go | 依赖 repo.AddSessionUsage（GORM）；priceOf 可并入 agentkit/llm/cost.go（小件，随手批） |
| 派发守卫 Guard（allow 矩阵/maxDepth/自派发拒绝） | engine/dispatch/guard.go | 小而完整，抽 `EdgeSource` 接口即可沉；本轮排期未纳入 |
| 决策 TraceNode/分歧仲裁 | scheduler/intent.go | 是 bianque 路由规范的实现（P0-P6 阶梯），沉淀=规范入库，需另行拍板 |
| obs.go 用量采集收敛 | internal/llm/obs.go | agentkit/llm.NewUsageHandler 已有 Labels 版同构；收敛是 bianque 侧重构（类型化归因改 Labels），动面大，单独立批 |

## 3. 本批落地（agentkit v0.9.4，commit 3f9ad15，已推送）

### 3.1 llm.FailoverModel（新能力，填补空白）

- bianque 批次十五的 `failoverModel` 提升：eino `BaseChatModel`/`ToolCallingChatModel` 双形态主备装饰器；主失败且调用方 ctx 存活 → 切备重放（Stream 仅首块前可切；ctx 取消/超时原样上抛）。
- 全局钩子 `OnModelFailover` 改为实例字段 `OnFailover`（对齐 Resilient.OnFallback 风格）。
- 定位：`Resilient` 只覆盖 agentkit Generator 客户端路径，本装饰器填补 ReAct 主路径（ADK 直调裸模型）降级空白；刻意不做熔断/预算（可与 Resilient 叠加）。
- 切换决策恒真的理由保留原注释：确定性错误在主备异端点/异凭证时能救，误切代价仅一次备模型调用。

### 3.2 agentrun 副作用感知重试守卫（内建安全默认）

- `RunWithRetry`/`RunWithEventsAndRetry` 原先**无条件重跑**首轮失败——变更类工具已生效时即重复副作用。现默认守卫：首轮调过变更类工具后不整体重跑，错误 `%w` 包原始原因；`Config.RetryAfterMutation=true` 解除（行为变化，CHANGELOG 标注）。
- 导出 `MutatingVerbs`（动词段表可扩展）、`IsMutatingTool`（下划线分段**精确**匹配，use_skill/get_running_config 不误判）、`SideEffectTracker`（事件回调观测器，Wrap 透传）。

### 3.3 router 词表匹配内核（纯函数）

- `KeywordHit`（子串+否定前置守门：15 字节回看窗口；有没有/是不是/要不要疑问构式先剥离再判）、`KeywordHitBoundary`（拉丁词边界）、`KeywordHitExcept`/`KeywordHitBoundaryExcept`（排除构式）。三重守门都只作废该处命中；`OnNegationHit` 观测钩子。
- 中文语言层通用、无领域词；与 router.New 的 LLM 分类互补（词表兜底优先于 LLM）。
- 未沉：HardRule 结构与 ValidateAndBuild 校验矩阵（绑 bianque Registry 拓扑）。

### 3.4 logredact 反向合并（分叉清账）

- bianque 副本多 2 条规则合入 agentkit：凭证词键值对容忍 `: ` 空格形态（private-key/secret_key/passphrase/client_key/kubeconfig）、PEM 私钥整段打码。

### 3.5 bianque 消费侧

- `internal/llm/failover.go(+test)` 删除；`router.go` wrapFailover → `agentkitllm.NewFailoverModel`，`OnModelFailover` 包级变量留 bianque（闭包运行时读取，main 装配时序无关）。
- `runner`：本地动词表/判定函数删除 → `agentrun.IsMutatingTool`；`mutatingCalled` 布尔 → `SideEffectTracker`；TestMutatingTool 留存为对库语义的契约断言。
- `internal/agents/routing.go`：内核 ~140 行删除，`KeywordHit` 四件套一行转发 `agentkit/router`；`OnNegationHit` 变量删除，main.go 改注册 `routerkit.OnNegationHit`。
- `internal/logredact`、`internal/strutil` 包删除；12 文件 import/调用替换（`strutil.Truncate` → `textutil.TruncEllipsis`，语义等价含 n<=0 分支）。

## 4. 验证

- agentkit：`go build ./...` + `go test ./...` 全绿（新增 failover 6 用例 / sideeffect 6 用例 / keyword 6 用例 / logredact 3 用例）。
- bianque：`go build ./...` + 全量 `go test ./...` 全绿。
- mock e2e：`BQ_E2E_PORT=8934 scripts/e2e-acceptance.sh` 隔离沙盘全量通过（**163/163**，与批次十五基线持平）。

## 5. 后续批次建议（优先级序）

1. 澄清续跑状态机入 agentkit（新包 `clarify`：分支表+回答→目标；存储接口留调用方）；
2. 派发守卫 Guard（抽 EdgeSource）+ priceOf 并入 llm/cost.go（两个小件凑一批）；
3. obs.go 收敛到 agentkit NewUsageHandler（Labels 化归因，动面大需回归）；
4. 可靠 SSE 事件流模式落点拍板（agentkit 新包 vs ekit hertz 适配）；
5. 恢复循环/PublishUsage 待 TaskStore/Sink 抽象成熟再动。
