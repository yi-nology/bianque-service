# 水平扩展就绪设计（Scale-Out Readiness）

> 批次四十九，2026-09-21。驱动场景：扁鹊服务多副本水平扩展（N 实例共享 PostgreSQL，
> 前置负载均衡，任一副本的 dispatcher 可认领任一 created 会话）。本文盘点各子系统
> 在多副本下的形态：已就绪 / 副本本地（天然隔离）/ 需要注意，并给出中期立项项
> （授权作用域、MCP 池、memory 提取）在多副本语义下的设计修正。

## 1. 多副本模型（现状事实）

- **认领**：dispatcher 周期扫 `status='created' AND (owner='' OR owner=<me>)` 条件
  迁移认领（repo_session.go），owner 记录执行副本；跨副本死主由
  `recoverDeadOwner`（30m 事件静默）回收。
- **共享真相源**：PostgreSQL 单库——sessions/steps/events/approvals/feedback/
  chain_resume/session_compact/session_todo 全部随库共享。
- **副本本地**：MCP 客户端池（每副本独立拉起 tools 子进程）、breaker/failover 状态、
  governor 在飞计数、运行中协程与取消句柄。
- **跨副本控制面**（已就绪）：取消 `session_cancel_requested` 控制事件 + 1s 轮询
  （409→202 语义）；审批决策经 PG 行 + 恢复循环（宽限期 30s 防多副本碰撞）。
- **数据库连接池（副本预算的硬约束）**：每副本各自持有连接池
  （`storage.pool.max_open_conns`，缺省 10）。**PG 的 `max_connections` 是全局
  预算**，故多副本必须满足：

  ```
  副本数 × max_open_conns ≤ PG max_connections 的 80%
  ```

  剩 20% 留给运维/监控/备份/迁移连接。此前 platform 侧**不设上限**
  （database/sql 缺省 MaxOpenConns=0 = 不限），多副本下必然打满 → 全站
  "too many clients"（生产就绪阻塞项 Top10 #2）。2026-10-20 起有有界缺省 +
  显式 0 拒载 + 启动日志打印实际生效值。**扩副本时先改这个数**，别等
  "too many clients" 现场。

## 2. 各子系统多副本形态

| 子系统 | 形态 | 说明 |
|---|---|---|
| 会话认领/生命周期 | ✅ 已就绪 | owner 条件迁移；恢复循环双档阈值 |
| 环节/事件/审批/反馈 | ✅ PG 共享 | 任一副本写、全副本可读 |
| 跨副本取消 | ✅ 控制事件 | 批次三十四 P2-1 |
| 配额 | ✅ PG 共享 | `bq_quota_usage` 按 identity/day 计数，多副本天然合并 |
| 链断点续跑锚点 | ✅ PG 共享 | `bq_chain_resume` 单行，任一副本折叠/续跑同源 |
| 会话任务清单 todo | ✅ PG 单行 | 批次四十九升级：`bq_session_todo`（进程内实现保留为单副本兼容路径） |
| MCP 工具池 | ⚠️ 副本本地 | 每副本独立拉起 tools 子进程——天然隔离；池加固三件套（idle grace/revalidate/generation fencing）为副本内优化 |
| 模型并发治理 governor | ⚠️ 副本本地 | 每副本各自限在飞 N，全局上限=N×副本数；全局配额协调不建议（PG 共享计数器每次调用多一跳延迟）。**N 缺省为 0 = 不限**（`llm.call_concurrency` 未配或显式 0）——此时全局上限不是「N×副本数」而是**无限**，扇出高峰直打上游端点（批次二百二十九实证：阿里 token plan 突发 429）。未设限时启动打 WARN 显性化 |
| breaker/failover 状态 | ⚠️ 副本本地 | 各副本独立熔断——同一坏端点每个副本独立探测，可接受（熔断语义本就允许重复探测） |
| 意图路由/链选择 | ✅ 无状态 | 纯函数+配置 |
| 会话对话模式/思考档位 | ✅ 会话行 | PG 共享 |

## 3. 中期立项项的多副本修正（设计约束前置）

### 3.1 授权作用域三档（对标 ZCode permission service）

- **会话级「不再问」**：ZCode 是进程内 ruleset（随 app 实例消亡）——扁鹊多副本下
  会话轮次跨副本漂移，**必须落 PG**（会话行 JSON 字段或 `bq_session_permission`
  表），语义为「绑定会话而非绑定副本」。
- **项目级持久规则**：PG 表天然跨副本 ✓。
- **alwaysAsk（模式不可豁免）**：声明在工具契约（bianque-tools annotations 推导），
  无状态 ✓。
- 判定管线本身（三值 allow|ask|deny + 优先级顺序）无状态，副本无关 ✓。

### 3.2 MCP 池长跑三件套（idle grace / 原地 revalidate / generation fencing）

- 副本独立池=天然隔离，三件套照抄无跨副本交互；
- tools 子进程每副本一份，**发版时所有副本都要换二进制**（rsync 全副本，滚动重启）；
- 若未来 tools 改为 TCP 共享单例，连接代 fencing 升级为必选（共享连接的迟到回调
  会跨副本串扰）。

### 3.3 memory / 诊断知识自动沉淀（若立项）

- 提取调度器的后台旁路任务在多副本下会 N 副本重复执行——必须走**幂等 claim**
  （复用 dispatcher 的 owner 认领模式：cursor 存 PG + 条件 UPDATE 抢占）或
  leader 选举（PG advisory lock）；
- 提取产物（知识文件）写入需内容寻址或 originSessionId 溯源章去重（ZCode
  origin-session.ts 形态）。

### 3.4 定点 reopen 合议回路（若立项）

- 轮组状态在 PG（steps/chain_node 事件）✓ 天然跨副本；
- reopen 决策点在编排协程内（认领副本独占执行）✓ 无跨副本竞态。

## 4. 工具与运维注意

- **tools 二进制每副本一份**：发版 = rsync 全副本 + 滚动重启（正在执行的轮会被
  恢复循环按 deny-by-default 收敛——发布窗口避开长链会话）；
- **e2e 并行端口隔离**纪律不变；
- `llm.call_concurrency` 全局上限 = N × 副本数（每副本独立计数），配额紧张时按
  副本数折算。

## 5. 明确不做

- 会话粘性（sticky session）：认领模型已消除对副本亲和的依赖；
- 全局在飞配额协调（PG 计数器每次调用一跳）：延迟代价 > 收益，保持副本独立计数；
- 分布式 todo 锁：单行 upsert 已是原子，无需锁。
