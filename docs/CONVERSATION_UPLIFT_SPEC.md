# 扁鹊对话引擎改进规划（对标 ZCode 挖掘结论）

> 状态：**已实施（批次三十四，2026-09-21；P1-P3 全量，P3-4 按本篇 §6 裁定继续挂起）**。
> 规划时间：2026-09-21；当日用户拍板「P1-P3 都做」并全量落地，落地账目见 CHANGELOG.md 同日条目。
> 输入：`docs/ZCODE_RESEARCH.md`（ZCode 中断/续跑/思考实现挖掘）+ 扁鹊四条线现状摸底（2026-09-21，file:line 以当日工作区为准）。
> 范围：对话引擎面（中断/插话排队/自动续跑/思维链）。产品面既有缺口（告警回写、分析器覆盖、IM 入站、RBAC 等）不在本篇，沿用 2026-09-14 对标总设计的清单。

## 1. 现状速览（四条线）

| 线 | 现状 | 核心证据 |
|---|---|---|
| 中断 | 协作式取消三原因（ErrUserCancelled/ErrSteered/ErrSessionDeadline），信号先行+条件迁移+detached 收尾；取消仅本副本生效 | scheduler.go:238-249、:110、:292-301；session_svc.go:180-243；recovery.go:41-56 |
| 插话排队 | pending_input 单列 `\n` 拼接伪队列；成功收尾续跑、失败不续；takeover 覆写顶掉列中文本 | repo_session.go:72-81、:95-100；scheduler.go:372-383；session_svc.go:268-335 |
| 自动续跑 | 排队续跑无预算上限、每轮重置墙钟；recoverStall 事件静默判死（10m/30m 两档）；automation 锚点链式续约有三重防双跑 | scheduler.go:264-283；recovery.go:114-176；automation_runner.go:41-63 |
| 思维链 | reasoning_content 经 eino 透传→EventReasoning→bq_event+SSE→ThoughtStream 按 agent 聚合；16K 截断；无 per-request thinking 开关；前端不聚合 reasoning_tokens | steps.go:168-209；scheduler.go:251-253；thoughtStream.ts:16-35；usage.ts:44-64 |

与 ZCode 的逐项映射见 `ZCODE_RESEARCH.md` §4。结构性问题归纳为四条：**队列不真、中断无痕、续跑无界、跨副本不可控**。

## 2. P1 — 对话引擎核心补强（建议下一批次收口）

### P1-1 排队输入真队列化

**现状与问题**：多条排队输入以 `\n` 拼进单个 `pending_input` 列一次性消费（repo_session.go:72-81）——不可逐条溯源、无总长上限（单条 8000 字节但可无限次叠加，session_svc.go:55 + repo_session.go:77-79）、takeover 覆写顶掉的排队文本只剩事件流残影（repo_session.go:91-94）、取消时静默清空。

**方案**（对标 ZCode `session_input` 表）：
- 新表 `bq_session_input`：`id / session_id / admitted_seq（会话内单调） / content / status(admitted|consumed|cancelled|discarded) / reason（cancelled_by_user|taken_over|session_resumed|…） / created_at / consumed_at / consumed_session_round`，索引 `(session_id, admitted_seq)`。
- 注入路径改写：`QueueSessionInput` 改插行（保留 pending_input 列一版兼容读，消费后清空旧列，下一版删列）；逐条记账，**消费时合并本轮全部 admitted 拼接为一轮输入**（保持现有成本模型——扁鹊一轮是多专家编排，逐条开轮成本过高），逐条标 consumed 并回填轮次。
- 钳制：单会话排队上限 8 条 / 总量 64KB，超限 400 带 reason（对标 ZCode `input_too_large` 枚举）。
- 状态联动：takeover 覆写→被顶条目 `discarded(taken_over)`；取消→全部 `cancelled(cancelled_by_user)`（复用现有 ClearSessionPendingInput 调用点）；重启恢复→admitted 残留 `discarded(session_resumed)`（对标 ZCode 不跨重启存活）。

**验收**：并发注入逐条不丢（e2e 双写并发用例）；事件流每条 user_input 气泡可追溯到独立行；超限 4xx 文案明确；取消后队列逐条 cancelled 事件齐全（前端 dropped 判定 timeline.ts:329-349 不回归）。

### P1-2 失败路径的排队语义收口

**现状与问题**：成功收尾检查队列续跑（scheduler.go:372-383），失败路径不消费也不明示（:374）——排队文本悬挂在列里，用户无感知；`pending_input 无总长上限`与`失败悬挂`叠加会出现"失败后下下一次注入把旧排队一起带上"的隐式行为。

**方案**：失败收尾时队列非空→会话落 `needs_review` 并发 `queue_abandoned` 事件（列出未消费条数），同时清空队列列（条目落 `discarded(session_failed)`）；是否自动重试一轮走配置 `scheduler.retry_with_queued_on_failure`（默认关）。ZCode 的对应语义是"中断后 autoDrain 自动关闭、队列不自动续跑"——扁鹊取同一保守取向，但要把"不跑"明示出来而不是悬挂。

**验收**：失败+排队用例中时间线出现明示事件；重试开关开启时走一轮完整 HandleTask 且轮次计数可查。

### P1-3 中断占位结果（被中断环节对 LLM 与用户双可见）

**现状与问题**：取消即 ctx 硬中止，环节以 degradedReport/error 收尾（steps.go:237-243），**LLM 不知道"工具/环节是被用户中断的"**，下一轮对话历史里只有接管摘要槽（steer.go:28-53 只拼成功环节）；时间线上被取消环节表现为普通 failed/degraded，无"已中断"语义。恢复循环收敛（deny by default 落 failed，recovery.go:123-128）同样不产生中断占位。

**方案**（对标 ZCode `[Tool execution was interrupted before resume]`）：
- 环节状态新增 `interrupted`（或 failed+`interrupted:true` 标记位，倾向前者，走 vocab.ts 词表补"已中断"人话）；取消/超时/停机恢复三类路径统一把中断环节标 interrupted，报告固定前缀"该环节在执行中被中断（原因：用户取消/超时/进程重启），无产出或产出不完整"。
- 下一轮上下文：dialogueHistory 的"上一轮系统结论"槽与 flowInput 注入如实携带 interrupted 环节清单，让 LLM 在续跑轮自行决定重做/跳过——这正是 ZCode"半截输出回灌历史"的编排版。
- steer.go:37 的"只计成功环节"过滤不变（interrupted 本就不算产出）。
- 前端：环节卡"已中断"徽标（区别于失败红），恢复循环收敛的会话报告同步引用占位清单。

**验收**：取消→续跑用例中，下一轮 prompt 快照（mock 模式）含 interrupted 清单；时间线徽标三态（成功/失败/中断）齐备；恢复循环收敛用例报告含占位说明。

### P1-4 自动续跑预算与护栏

**现状与问题**：排队续跑无轮数/token 上限、每轮重置会话墙钟（scheduler.go:264-275 每 HandleTask 独立计时）——理论上一直有新输入就一直跑；`SessionTimeout` 可选 0=关闭。全库唯一的预算概念是 automation MaxRuns。

**方案**（对标 ZCode 预算块，取其简版）：
- `conf scheduler.max_auto_continues`（默认 5；0=禁用自动续跑，负数=不限）：续跑轮次写会话列（复用 session 行加 `auto_continues` 计数），达限后不再自动开轮，改落 `needs_review` 终态+通知（复用 automation_svc 的终态推送链）。
- `conf scheduler.session_token_budget`（可选，0=不限）：`AddSessionUsage` 已有会话级累加（scheduler/usage.go:18-42），超限同上收敛。
- 墙钟：新增 `scheduler.continuation_wall_clock = per_turn|shared`（默认 per_turn 保持现状），shared 模式下续跑轮沿用首轮 deadline——为长对话场景提供"总会话有时限"的选项。
- 事件：续跑事件（`continued:true`）载荷补 `continuation_round/max_auto_continues`，前端气泡可展示"第 2/5 次续跑"。

**验收**：达限用例落 needs_review+通知；0/负数语义有 e2e；shared 墙钟用例超时被掐且终态 timed_out 而非无限续。

### 顺手项（并入同批次）

- **P2-2 前端 reasoning_tokens 聚合**（半小时级小活）：usage.ts:44-64 补 reasoning_tokens 累加，UsageDigest 加字段，成本卡/会话详情展示推理 token——后端 llm_usage payload 已带（scheduler/usage.go:23），纯前端活。

## 3. P2 — 体验与多副本面（第二批）

### P2-1 跨副本取消信号

**现状与问题**：cancels map 进程内（scheduler.go:110），running 态跨副本取消直接 409"不在本副本执行"（session_svc.go:227-230），最坏等 recoverStall 30 分钟档收敛——用户视角"点了取消没反应"。

**方案**：不加新基建。发布 `session_cancel_requested` 控制事件进 bq_event（eventbus 的 1s PG 轮询兜底跨副本已存在，biz/handler/bianque/bianque_api.go:117-200 的订阅-回放链复用）；各副本调度器订阅该事件类型→命中本地 cancels map 则 `CancelCause(ErrUserCancelled)`。服务层 409 改 202"取消已受理"（异步生效，前端沿用现有轮询自然收敛）。审批闸门（decided_by=system_policy）语义不受影响。

**验收**：双副本 compose 部署下取消他副本 running 会话 ≤3s 生效；重复取消幂等。

### P2-2 （已并入 P1 批次）前端 reasoning_tokens

### P2-3 排队管理面（依赖 P1-1）

**方案**（对标 ZCode reorder/delete/sendNow）：`GET /api/v1/sessions/:id/queue`（列 admitted 条目）、`DELETE /api/v1/sessions/:id/queue/:input_id`（标 discarded(user_removed)）、`POST …/queue/:input_id/promote`（立即置顶/触发 takeover 路径）。前端：会话头排队气泡点开队列抽屉（列表/删除/立即执行），状态四态复用 UserMessage.tsx 词表。
**验收**：IDL+hz 生成链路通；e2e 覆盖三端点；抽屉与气泡状态机一致。

### P2-4 会话级思考深度开关

**现状与问题**：只有 deep/fast 模型分档路由（router.go:86-89 StrongPrefixes + 设置页三角色 LLMRoles），无 per-request reasoning 参数；会话级无法"这轮别思考/多思考"。

**方案**（对标 ZCode thoughtLevel，取简版）：会话级 `thinking` 开关（off/on/auto）+ 透传骨架——OpenAI 兼容 extra_body 参数名可配（阿里 GLM 端点为 `enable_thinking`/`thinking.type`，落地前在 215 现役端点实弹核实一次）；`auto`=不传参走端点默认。mock 模式同步仿真（off 时 mockReasoning 置空，防思维流空态假象）。设置页放会话/全局两档。**不做** effort 分级枚举与 budget_tokens（当前端点用不上，骨架留扩展位）。

**验收**：off 档实弹（215）思维流为空且 token 下降；auto 不传参回归零差异；mock 断言更新。

## 4. P3 — 远期/待拍板

| 项 | 内容 | 前置 |
|---|---|---|
| P3-1 目标驻留模式 | 对标 ZCode goal-continuation：会话绑定长目标（"把这台机器的负载根因查清并闭环"），turn 空闲且目标 active 时以 model-only 合成消息续跑；**复用 judge 角色做完成验证器**（无工具权限、passed/nextAction 两字段、验证失败按未完成），预算块进 prompt。扁鹊 judge 基础设施（internal/engine/scheduler/judge.go + LLMRoles.Judge 热换装）齐备，主要新事物是 session_target 表与续跑循环 | P1-4 的预算护栏先行；产品语义需拍板（与 automation 的分工：automation=时间驱动，target=目标驱动） |
| P3-2 续跑前 judge 验证 | 每次自动续跑前 judge 轻量验证"上轮产出是否已满足用户诉求"（对标 verifier），passed 则不续跑直接收尾——省一轮编排成本 | P3-1 或独立先行 |
| P3-3 截断链统一 | reasoning 16K/user_input 2K/历史 300/结论 1600/摘要 150/1200/参数 500/结果 2000 八处阈值收单源（textutil 常量注册表+文档化口径） | 纯重构，低风险 |
| P3-4 跨供应商思维链归一 | 现状仅 OpenAI 兼容透传（GLM reasoning_content 可用）；接原生 Anthropic 才需要归一层（thinking block+signature 剔除伪造） | 现实优先级低（阿里端点），挂起 |
| P3-5 反问轮观测 | 澄清反问轮补最小可观测事件（现仅 intent_routed 的 question，scheduler.go:562-568 刻意无编排事件） | 小活，随手批 |

## 5. 分期建议

- **批次三十四（P1 全部 + 顺手项）**：P1-1 真队列 → P1-3 占位 → P1-4 预算 → P1-2 失败语义 → reasoning_tokens。都在 repo/scheduler/service/前端 usage 四个面，一次收口；e2e 预计净增 12~18 例。
- **批次三十五（P2-1 + P2-3）**：跨副本取消 + 队列管理面（IDL 变更走 idl/bianque.thrift + make idl-gen）。
- **批次三十六（P2-4 + P3 拍板项）**：thinking 开关实弹核 215 端点后落；P3-1/P3-2 拿产品语义拍板再排。

## 6. 风险与约束

1. **工作树现状**：settings 页+ChatGPT 布局两批改动未提交（biz/model/settings/、web/src/components/settings/ 等）——本规划不动这些文件；动手前先核对 git log（用户会中途自行提交）。
2. **IDL 纪律**：新端点走域文件 + hz 生成（make idl-gen），biz 三层全量生成有追加式残留坑；POST 必带 JSON Content-Type 的 e2e 惯例不变。
3. **e2e 基线 352 全绿**：P1-1 动注入路径，timeline.ts:329-349 的气泡四态判定与 A46-A48 标准化用例是回归高危区，先补快照断言再动。
4. **行为兼容**：P1-4 的墙钟 shared 模式与 P1-2 的失败清队列都是行为变更，一律配置化+保守默认（保持现状）。
5. **多副本**：P2-1 依赖 eventbus PG 轮询的 1s 延迟，取消语义从"同步 409"变"异步 202"是 API 契约变更，前端 loading 态需同步改。
6. **不引入的复杂度**（明确不做）：SSE 断流恢复层（扁鹊请求粒度小、重试成本低）、双击 Esc 类按键语义、`<think>` 标签兜底、跨供应商归一（挂 P3-4）、前端 part 状态机（扁鹊事件流形态已够用）。

## 7. 一页拍板单

| # | 决策点 | 建议 |
|---|---|---|
| 1 | P1 批次是否立项 | 建议立项（四项都是结构性补强，互相独立可拆） |
| 2 | 队列消费模型：合并一轮 vs 逐条开轮 | 建议合并一轮（成本模型不变，逐条记账溯源） |
| 3 | 被中断环节：新状态 interrupted vs failed+标记 | 建议新状态（词表/徽标/上下文注入三处都干净） |
| 4 | 续跑默认上限 | 建议 max_auto_continues=5 起步 |
| 5 | 跨副本取消 API 语义 409→202 | 建议改（配前端 loading 同步改） |
| 6 | P3-1 目标驻留模式是否排期 | 待产品语义拍板（与 automation 分工先讲清） |
