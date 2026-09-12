# 自动化（Automation）：ekit 定时器驱动的定时会话需求（提案）

日期：2026-09-11 ｜ 状态：**已实施**（MVP 全量：CRUD/双触发/链式续约+扫描兜底/重叠/错拍/自愈/审计/通知/控制台页/e2e A28；单测 17 + miniredis 双副本 + e2e A28 十项全过（153/153 基线轮；优化轮总分为 144/5，5 失败均系与他人实例共用 bin/data 的并行干扰，与自动化无关）+ 浏览器级 UI 冒烟） ｜ 依赖：ekit `pkg/timex/cron` + `data/timertask`、既有会话全链（dispatcher/编排/审批/通知/审计）

> 实施落点（相对初稿的两处偏差）：①桥落位 `internal/service/automation_svc.go + automation_runner.go`（包内，随 Dispatcher 惯例，未另立 internal/automation 包）；②调度采用「链式续约为主 + 到期扫描兜底（SweepDue，分钟拍）」双通道——补住 crash 窗口与 re-arm 空隙，幂等由 run (automation_id, fire_ts) 唯一约束统一裁定。run 另有 run_pending 中间态 + 20s 接管时限（crash 残留重试）。优化批次（同日）：HandleFire 增锚点校验——只有当前锚点拍可执行，改期后在途旧任务死亡（杜绝双链并行与拍级 TOCTOU，兑现 §4.5 声明）；Update 区分触发面变化——普通编辑不再复活 completed 规则（防一次性意外重触发）；ListAutomations 按 created_at DESC 稳定排序。待拍板 §12 各项按建议值落地：错拍不补跑/重叠默认 skip/审批超时未动（Phase③ 原计划）/硬删保历史/表名 bq_automation(_run)。

**FR-11 对话式创建已实施（2026-09-12）**：巡检会话 succeeded 后经 bus 订阅者（main `automation-suggest`）发 `automation_suggested` 时间线事件（`internal/service/automation_suggest.go`）——草稿含 title/entry/input/host/cron_hint(0 9 * * *)；去重双闸=同会话幂等 + 存在同质（入口+输入+目标机，host 空与 localhost 同义）启用中规则则不再问。前端：时间线建议卡（AutomationSuggestCard，「创建定时任务」经 automationDraftStore 唤起全局预填抽屉，「忽略」localStorage 记忆）+ 抽屉抽取共享（规则页与建议卡同一 AutomationFormDrawer）。e2e A29 三断言（建议出现/幂等恰一条/批准后终态）；注意 A16 重启后服务带 BQ_MOCK_PLAN（requires_approval=true），A29 须先批准方案再等 succeeded。e2e 隔离化同日落地：二进制/数据/日志按 BQ_E2E_PORT 派生（bin/bianque-e2e-$PORT、data-e2e-$PORT），脚本 pkill/清库不再波及用户实例与并行 e2e；最终 e2e 157/157。

**FR-12 终态推送（2026-09-12 实施）**：`NotifySessionOutcome`（automation_svc.go，SetOutcomeHook 缝）+ notifier `AutomationOutcome` 卡（title/id/会话/终态/原因/深链）。坑：**失败路径的 session_finished payload 只有 {"error":...} 不带 status**（正常/审批过期/恢复收敛三处同形），必须回读 bq_session.status 作权威终态；实弹验证：MOCK_PLAN 强制审批路径 + approval.timeout=25s + 本地 webhook sink 捕获推送卡（含 #session= 深链）。

> 参照系：ZCode CLI 的自动化（Automation）——持久化排期实体，AI/用户创建后由宿主到点以自包含指令发起运行；重启存活、有限次自动完结、历史保留、可改可停。本需求把它移植到扁鹊：**到点动作 = 创建一条真实会话**，编排、风险守门、审批、报告、通知全部复用既有链路，不另造执行路径。

## 0. 问题陈述

扁鹊当前是纯「人问机答」：每次诊断/巡检都由人在控制台发起。高频场景——每日巡检、每晚安全日志核查、业务低峰期的负载取证——全靠人记得来点。`PHASE3_PLAN` 已把集群底座（选主/多副本派发）与审批超时的 timertask 化（`approval_svc.go` 注释「Phase③ 换 timertask RedisBackend」）列入计划，但**定时任务本体**没有任何工作包覆盖。

**目标**：新增「自动化」能力——用户排一条规则（cron 周期或一次性时间 + 入口 + 输入 + 可选目标机），扁鹊到点自动创建会话并跑完既有全链。standalone 用 ekit 单机定时器，cluster 用 ekit 集群定时器，业务代码对后端无感。

## 1. 与 ZCode 自动化的语义映射

| ZCode 语义 | 扁鹊对应 | 说明 |
|---|---|---|
| 持久化（重启存活、finite 完结后留历史） | `bq_automation` / `bq_automation_run` 两表 | DB 持久化，多副本共享 |
| cron 5 字段（本地时区）/ 相对一次性 delayMinutes | `trigger=cron` / `trigger=run_at`（RFC3339 绝对时间） | 相对时长由前端/调用方换算，服务端只收绝对时间 |
| recurring + maxRuns（有限次自动完结） | `max_runs`（0=无限；达到后 status=completed，不再续约） | 同 ZCode：完成的有限自动化保留可查 |
| title 保留自然语言排期短语 | `title` 必填 | 列表与通知里人读；改动触发同步校验 |
| prompt 自包含（到点不依赖创建时会话上下文） | `input`（≤8000，同 `maxInputLen`） | 到点原样作为会话输入 |
| 启用/更新/删除 | API 同名操作 | 删除软删？——**硬删 + 运行历史随 automation_id 级联保留**（待拍板 §12-5） |
| 一次性已过期不静默丢弃 | 晚到仍执行（EndTime≤now 的任务扫描即出） | 周期任务错拍不补跑（§4.3） |

## 2. 既有设施盘点（为什么这个功能便宜）

到点动作就是「创建会话」，因此**执行面零新增**，全部继承：

- 入口合法值 `incident|patrol|query`（`session_svc.go` validEntry）与输入上限 8000 直接复用；
- 编排派发已双跑安全：`Dispatcher`（leader 轮询 `ClaimPendingSessions`，created→running 条件迁移）——自动会话与手工会话走同一条认领路径；
- P0 红线守门、决策树路由、审批（deny by default、L4 双确认）、凭证 per-use 归因、SSE 时间线、报告 charts：自动会话天然继承，**自动化不提供任何绕过审批的通道**；
- 通知：`notifier` 四通道（wecom/dingtalk/feishu/raw）现成，接失败推送即可；
- 审计：`bq_audit`（type 前缀过滤）现成；
- 前端：App.tsx view switch 已有 experts/skills/credentials/plugins 四个先例，新增 automation 页同构。

缺的只有一块：**「时间到 → 建会话」的调度桥**。这正是 ekit 两个定时器的用武之地。

## 3. 核心模型

### 3.1 bq_automation（规则表）

| 字段 | 类型 | 说明 |
|---|---|---|
| id | varchar(32) PK | `auto-` 前缀随机串（复用 randChars 风格） |
| title | varchar(128) NOT NULL | 人读名，创建时保留用户原话排期短语 |
| enabled | bool | 启停（停用不删，历史保留） |
| trigger_type | varchar(8) | `cron` \| `run_at` |
| cron_expr | varchar(64) | trigger_type=cron 必填；ekit `cron.Parse` 5 字段（限 5 字段，秒级不暴露） |
| run_at | timestamptz | trigger_type=run_at 必填；一次性 |
| entry | varchar(16) | incident\|patrol\|query |
| input | text ≤8000 | 到点会话输入 |
| host | varchar(255) 空 | 可选目标机（经 ProbeHost 语义校验，探测失败仅告警不阻塞） |
| overlap_policy | varchar(8) | `skip`（默认）\| `parallel` |
| max_runs | int | 0=无限 |
| run_count | int | 已触发（不含 skipped） |
| status | varchar(16) | `active` \| `completed`（run_count 达 max_runs 或一次性已触发）\| 由 enabled=false 表达停用 |
| next_run_at | timestamptz | 冗余下次触发时间（列表展示 + 对账） |
| last_run_at / last_session_id | | 最近一次实跑结果速览 |
| created_by / created_at / updated_at | | created_by=JWT sub，审计归因 |

### 3.2 bq_automation_run（运行历史表）

| 字段 | 说明 |
|---|---|
| id, automation_id, fire_ts | fire_ts=本次预约触发时刻（Unix 秒）；(automation_id, fire_ts) 唯一约束——**运行幂等键** |
| status | `created`（已建会话）\| `skipped_overlap`（上轮未终态跳过）\| `failed_enqueue`（派发失败） |
| session_id | status=created 时非空，控制台跳转锚点 |
| created_at | |

## 4. 调度引擎设计（ekit 桥）

### 4.1 组件与后端选择

新建 `internal/automation` 包（桥 + 服务装配；CRUD 仍归 `internal/service/automation_svc.go`，遵循 service 层惯例）：

```
cron.Parse(expr) ──Next()──► 链式续约桥 ──Send(Task)──► timertask.TimerTask 接口
                                              ├── standalone：timertask.NewLocalBackend（单机定时器）
                                              └── cluster：timertask.NewRedisBackend("bianque.auto", client)（集群定时器）
```

- 业务只面向 `timertask.TimerTask` 接口（Send/Start/PendingCount），后端按 `conf.Mode` 装配——这正是该接口双实现的设计意图；
- ekit cron 侧用 `Parse`（5 字段 + `@daily` 等简语 + `@every`）与 `NextSchedule`（前端「未来 5 次触发」预览）；ekit cron 包无 runner，**由本桥承担循环**，不引第三方 cron 库；
- Redis 客户端 cluster 模式已要求（conf 校验 redis.addr），go-redis v9 已在依赖树。

### 4.2 链式续约（核心机制）

每条 active 自动化在队列里**恒有一条「下一次触发」预约**：

1. 预约：`Task{ID: "auto:<automation_id>:<fire_ts>", EndTime: fire_ts, Action: "automation.fire", Param: automation_id}`；
2. 到点 handler：校验规则仍存在、enabled、status=active、run_count 未达上限 → 否则**丢弃且不续约**（脏任务自愈，见 4.4）；
3. 执行：重叠检查（skip 策略且上一 run 会话非终态 → run 记 skipped_overlap，不建会话）→ `CreateSession(entry, input, host)` → 写 run(created, session_id) → notifier 不推成功（终态推送属 P1）；
4. 续约：cron 任务算 `Next(now)` 再 Send；run_at 任务不续约并置 completed；run_count+1 达 max_runs → 置 completed 不续约。

**为什么链式续约**：ekit `TimerTask` 无 Remove/Cancel API——已投递任务不可撤销。链式续约把「禁用/删除/完结」的语义收敛为「到点时校验后不再续约」，一条机制覆盖全部生命周期变更，无悬挂任务。代价是每次重启需 re-arm（4.3）。

### 4.3 恢复与错拍（misfire）

- **boot re-arm**：进程启动对每条 enabled/active 自动化 Send 下一次预约。standalone 的 LocalBackend 任务在内存（重启即丢）必须重建；cluster 的 Redis 任务仍在，但 Send 幂等（4.5）使 re-arm 无害且补齐「创建后从未 re-arm」的窗口；
- **周期错拍不补跑**（对齐 ZCode：只锚定未来时刻）：停机期间错过的拍直接跳过，re-arm 时 `Next(now)` 从当前时间起算，仅对「发现预约已过期」补一条 run(skipped, reason=misfire) 留痕；
- **一次性晚到仍执行**：run_at 任务 EndTime≤now 即出队，晚到（停机跨过触发点）照常建会话——对齐 ZCode「过期一次性顺延不丢」的精神；
- Redis 优雅停机回灌、崩溃 at-most-once、死信 ZSet（≤10000）语义全部继承 ekit 实现，桥不重复造。

### 4.4 幂等与双跑防线（本需求最高风险点，写死在 spec）

- **任务 ID 含 fire_ts**：`auto:<id>:<fire_ts>`；
- **Send 必须显式固定 `CreateTime`（=EndTime）**：RedisBackend 的幂等靠 ZAdd member（=整个 Task JSON）去重，CreateTime 若让 Send 默认填 now，同一预约两次 Send 会产生两个不同 member → 到点双跑。固定 CreateTime 后同 ID 同 fire_ts 的 JSON 字节级一致，ZAdd 天然去重；
- **兜底**：run 表 (automation_id, fire_ts) 唯一约束——handler 建会话前先插 run，冲突即说明他副本/上次已跑，直接放弃。双保险覆盖 Redis 幂等被绕过的一切路径（如未来换 backend）；
- **多副本单触发**：RedisBackend Lua 原子 claim 保证同一条任务只被一个副本消费；会话编排再经 Dispatcher leader 认领，与多副本派发机制正交。

### 4.5 生命周期操作语义

| 操作 | 即时生效路径 |
|---|---|
| 新建 cron | Send(next_run_at) + 落库 |
| 新建 run_at | Send(run_at) + 落库 |
| 启用 | 同新建（若已有未到期同 fire_ts 预约，幂等） |
| 停用 | 只改 enabled，预约到点自愈丢弃 |
| 修改 cron/max_runs | 改库 + Send 新 next（旧预约到点发现 fire_ts 不匹配 next_run_at 亦丢弃——ID 自带 fire_ts 天然区分新旧锚点） |
| 删除 | 硬删规则行，run 历史保留；预约到点自愈丢弃 |
| 立即执行 | 直接 CreateSession + run 记录（fire_ts=now，不动排期锚点） |

### 4.6 与审批超时 timertask 化的合流（附带机会）

`approval_svc.go:161` 注释已规划「Phase③ 换 timertask RedisBackend」。建议随本需求同一个 RedisBackend 装配顺迁（buzType 区分：`bianque.auto` / `bianque.approval`），集群下审批超时撤销从 AfterFunc+Sweep 升级为跨副本持久任务。**不阻塞本需求**：若评审认为范围过大，审批侧保持现状，仅预留 buzType 惯例（待拍板 §12-4）。

## 5. 功能需求清单

| # | 需求 | 优先级 |
|---|---|---|
| FR-1 | 自动化 CRUD + 启停（写操作 JWT，created_by=JWT sub） | MVP |
| FR-2 | cron / run_at 两种触发；到点自动创建会话（entry/input/host） | MVP |
| FR-3 | 运行历史分页查询（run 状态 + 会话深链） | MVP |
| FR-4 | 立即执行（手动触发一次，不改排期） | MVP |
| FR-5 | max_runs 有限次自动完结（completed 保留可查） | MVP |
| FR-6 | 重叠策略 skip（默认）/parallel | MVP |
| FR-7 | boot re-arm + 错拍留痕；一次性晚到执行 | MVP |
| FR-8 | 触发重试耗尽（ekit WithOnFailure）→ notifier 推送 + 死信可查（PendingCount 入 /metrics） | MVP |
| FR-9 | 全操作审计（automation.created/updated/enabled/deleted/triggered → bq_audit） | MVP |
| FR-10 | 控制台自动化页（§7） | MVP |
| FR-11 | 对话式创建：专家在会话中经内建工具 `schedule_automation` 建自动化（创建免审批、走审计；到点执行仍全链审批） | P1 |
| FR-12 | 会话终态推送（failed/needs_review 推渠道） | **已实施 2026-09-12**：automation-watch 订阅 session_finished，仅自动化会话 failed/timed_out/needs_review 推送（成功与用户取消静默；失败路径 payload 缺 status 回读会话行）；hook 缝 SetOutcomeHook + 通知卡带 #session= 深链（App 深链处理对齐 approval） |
| FR-13 | 自动巡检 succeeded 报告自动归档知识库（与 WP-K1 联动） | **已被知识飞轮覆盖**（main knowledge-flywheel 归档全部 succeeded 会话，自动化会话天然包含），无需另做 |
| FR-14 | 多主机 fanout（host 列表逐主机建会话） | P2 |
| FR-15 | 事件触发（webhook/告警入参）与 Quiet hours | P2 |

## 6. API（IDL 增补草案）

```thrift
// 触发描述：cron 与 run_at 二选一
// POST /api/v1/automations            创建（重名 title 不限；cron 非法 400 带 ekit Parse 原始错误）
// GET  /api/v1/automations            列表（含 next_run_at/last_run_*）
// POST /api/v1/automations/update     更新（trigger 变更重算 next）
// POST /api/v1/automations/enabled    启停
// POST /api/v1/automations/delete     删除
// POST /api/v1/automations/:id/trigger 立即执行（返回 session_id）
// GET  /api/v1/automations/:id/runs   运行历史（分页，limit≤200 缺省 50，对齐 ListAudit）
// GET  /api/v1/automations/preview    cron 预览（expr → 未来 5 次 RFC3339；NextSchedule 实现）
```

时区约定：cron 按服务器本地时区（ekit `SpecSchedule.Location=time.Local`），前端表单显著标注当前服务器时区；跨时区部署说明进 DEPLOY.md。

## 7. 控制台（自动化页）

view switch 新增 `automation`（`components/automation/AutomationsView.tsx`），同 experts/credentials 页构：

- **列表**：标题 / 触发（cron 表达式或 run_at）/ 入口+目标机 / 状态（active·completed·停用）/ next_run_at 倒计时 / last_run 结果 / 启停·编辑·删除（删除二次确认）·立即执行；
- **新建/编辑抽屉**：触发类型切换（cron 输入 + 常用模板「每天 09:00 / 每小时 / 工作日 18:00」+ `preview` 接口回显未来 5 次；run_at 日期时间选择器）；entry 下拉；host（可空，提示 ProbeHost 校验）；input 多行文本（8000 上限计数）；max_runs / overlap_policy 高级折叠项；title 默认取用户输入的自然语言排期短语；
- **运行历史抽屉**：run 列表（时间 / 状态徽标 / 跳转会话时间线），skipped 标注原因（overlap/misfire）；
- 空态复用扁鹊品牌插画（心电待机）。

## 8. 安全与治理

1. **权限**：全部写 API 走既有 JWT 中间件；自动化以 `automation:<id>` 身份触发会话，run.actor 与会话审计归因到自动化，created_by 保留人类创建者——审批链上「谁批准」仍是真人 JWT，自动化不持有审批身份；
2. **红线不绕过**：自动会话与手工会话在决策树/P0 守门/审批 deny by default 上零差异；自动化配置本身不含任何工具/凭据引用，只含入口+输入文本，攻击面=「定时投放一段 user input」，与控制台手工输入同级；
3. **凭据**：自动会话按 host 命中凭证实例，per-use 审计照常归因（session_id 关联 run 可反查自动化）；
4. **配额防失控**：MVP 单实例自动化总数上限（建议 200，conf 可配）+ 单自动化并发会话 1（skip 策略兜底）+ 会话创建失败重试交给 timertask 重试（默认 3 次 5s）——重试的是「建会话」动作而非诊断本体；
5. **可观测**：`/metrics` 增 automation_fired_total / automation_skipped_total / automation_queue_pending（PendingCount）。

## 9. 明确不做（MVP 边界）

- 自然语言→cron 的服务端转换（由前端模板 + P1 对话式创建覆盖）；
- 秒级 cron（ekit 支持 6 字段，刻意不暴露）；
- DAG 依赖编排、自动化之间级联；
- 补跑/回填（catch-up）——错拍一律向前锚定；
- 自动化级别通知渠道覆写（统一走全局 notifier 配置）。

## 10. 验收（e2e 场景）

1. standalone `@every 3s`（测试档）→ 到点自动建会话跑 mock 巡检 → run(created) + 会话终态 + next_run_at 前移；
2. run_at 一次性 → 触发后 status=completed，无续约；
3. max_runs=2 → 两拍后 completed；
4. 停用后已预约任务到点 → 无会话产生（自愈），恢复启用后恢复触发；
5. 重叠：上轮会话未终态时到点 → run(skipped_overlap)，无新会话；
6. 重启进程 → re-arm 后仍按期触发（LocalBackend 重建验证）；
7. cluster（真 Redis 双进程或 miniredis，参照 ekit redis_miniredis_test.go 测法）→ 同一 fire_ts 仅一个副本建会话，另一副本 run 唯一约束兜底路径有日志；
8. 未带 JWT 写操作 401；bq_audit 出现 automation.* 记录；cron 非法表达式 400 且原文可读。

## 11. 分期与工作量预估

| 期 | 内容 | 规模感 |
|---|---|---|
| MVP | internal/automation 桥 + 两表迁移 + automation_svc + 8 个 API + 前端一页 + e2e 8 场景 | 与凭证平面单个 P 档相当；桥本体 ~300 行，大头在前端页与 e2e |
| P1 | FR-11~13（对话式创建 / 终态推送 / 知识归档联动） | 对话式创建需引擎内建工具 + 路由词表，单独批次 |
| P2 | FR-14~15 | 待真实需求驱动 |

## 12. 待拍板（评审焦点）

1. **周期错拍不补跑**（停机跨过的拍直接跳过、留 skipped 痕）——符合预期吗？替代：错过后首个 tick 补跑一次；
2. **重叠默认 skip**——巡检场景防堆积；若有人要「每拍必跑」用 parallel（不推荐默认）；
3. **对话式创建（FR-11）是否提前进 MVP**——这是 ZCode 自动化的灵魂场景（AI 在会话里替用户排期），但需动引擎工具面，建议 P1；
4. **审批超时顺迁 timertask（§4.6）**随本需求做，还是留在 Phase③ 原计划？
5. **删除语义**：硬删规则保留 run 历史（本 spec 选项）vs 软删（status=deleted 过滤展示）；
6. 表名 `bq_automation` / `bq_automation_run`、buzType `bianque.auto`。
