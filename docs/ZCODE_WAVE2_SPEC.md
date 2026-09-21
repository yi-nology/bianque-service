# 批次三十六：跨轮上下文记忆面（ZCode 对标第二波）

> 状态：已实施（2026-09-21，同日实弹）。
> 输入：zai-org/ZCode 完整源码仓勘探（apps/zcode-cli/packages/core 的 compact/context/system-reminder
> 三路勘探结论）+ 既有 `docs/ZCODE_RESEARCH.md`（第一波：中断/队列/续跑/思考，批次三十四已收账）。
> 范围：多轮诊断会话的上下文记忆面。第一波已收口的真队列/中断占位/续跑预算/跨副本取消/
> 思考档位/目标驻留不再重复。

## 1. 问题：跨轮记忆滚动蒸发

`bq_session.final_report` 是单列——每轮成功收尾覆写时上一轮结论即丢失；`dialogueHistory`
只能喂「近 8 条用户输入（各截 300 字）+ 上一轮结论（截 1600 字）」。多轮诊断的中期发现
（第 1 轮定位到的根因、第 2 轮排除的假设）在第 3 轮全部离开 LLM 上下文，模型重复探查或
自相矛盾——2026-09-20 实弹连追 5 轮的会话已暴露该形态。ZCode 的对应物是 token 压力触发
的两级压缩（microcompact 清旧工具结果 + summary compaction 保留最近轮次原文）；本批次
取其骨架做扁鹊简版。

## 2. 机制设计

### 2.1 折叠面（bq_session_compact，零 LLM 成本）

- **折叠时机 = FinalReport 被覆写之前**。五路覆写点各挂一次
  `foldHistoryOnOverwrite`：成功收尾主口（scheduler.go 成功收尾段）、接管（ErrSteered
  错误路径 + 成功收尾复查两处）、用户取消（错误路径）、失败说明、shared 墙钟过期超时。
  同一轮内各路径互斥返回，无双折叠。被覆写的旧结论原文追加进
  `bq_session_compact.pendings`（JSON 数组，旧→新，单条截 CapCompactPending=1600 字）。
- **容量护栏 MaxCompactPendings=4**：折叠停用/失败期间 pendings 不无限增长，超限丢最旧
  （丢出的信息量 ≤ 现状行为——现状只保留 1 轮）。

### 2.2 压力折叠（【历史压缩】judge 环节）

- **触发**：`EstimateTokens(摘要+pendings) > scheduler.compact_threshold_tokens`
  （缺省 2200 估算 token ≈ 3300 汉字 ≈ 2 轮完整结论+摘要；0=缺省，负=压缩面整体关闭）
  时，起一个【历史压缩】judge 只读环节（ops-scheduler → workflow/verdict-judge，
  dispatch 边复用目标核验同款），把旧摘要+更早结论折叠为结构化摘要（≤CapCompactSummary
  1200 字），保留最近一轮结论原文（preserved tail，对标 ZCode preservedSegment）。
- **成本纪律**：不超压力不动 LLM——常规会话每轮只多一行 upsert；折叠环节是收尾路径上的
  同步调用（下一轮认领以状态迁移为界，时序天然串行），仅长会话偶发。
- **降级裁决**：runAgentStep 对 LLM 失败返回 err==nil 的降级占位报告——按
  `isPlaceholder()`（结构化标记，非错误文本匹配）+ 空摘要双条件判失败，占位文本不采信
  当摘要（deny-by-default）。
- **熔断 CompactFailLimit=3**：连续失败 3 次停用本会话 LLM 折叠（继续追加原文，容量护栏
  兜底），对标 ZCode failureCount 熔断。
- **观测**：`history_compacted` 事件（before/after_tokens 估算口径、summary_chars、
  pending_count）+ 【历史压缩】环节留痕可回放、用量照常归因——对标 ZCode
  CompactStarted/CompactBoundary 双事件。

### 2.3 装配面（dialogueHistory）

- 槽位序：【历史对话】（近 8 条用户输入）→【此前诊断摘要】→【更早结论】（pendings
  逐条原文）→【上一轮系统结论】。折叠/读取失败静默降级为无摘要（fail-open，压缩面任何
  异常都不阻断编排）。
- **整块经 SystemReminder 包裹**（source=conversation_history）：用户输入与历史结论都是
  不可信内容，包裹前统一转义内嵌伪造的 `<system-reminder>` 标签（大小写/空白变体，
  对标 ZCode sanitizeSystemReminderBody）；包裹只进 LLM 面（flowInput），时间线等用户
  可见面不受影响。

### 2.4 system-reminder 统一注入通道（reminder.go）

- `SystemReminder(source, body)`：source 元数据声明来源 + body 防伪转义单源。本轮接入
  dialogueHistory 一处；目标续跑合成消息维持既有【目标续跑】自声明形态（该文本同时
  进时间线气泡与队列消费，双重职责，包标签会泄漏到用户可见面——留待队列条目带
  source 标记的后续改造）。

### 2.5 token 估算单源（tokens.go）

- `EstimateTokens`：字符÷3、CJK/Kana/Hangul/全角×2（对标 ZCode compact/manual.ts 本地
  估算口径）。只做「要不要压缩」的廉价预判，预算结算仍用 provider 真值（llm_usage）。

## 3. 明确不做（与 ZCode 的差距留档）

- **microcompact**（旧工具结果占位替换）：扁鹊没有逐消息历史回灌，无对应载体。
- **双源 token 计量**（provider usage 锚点+本地增量）：扁鹊历史槽是固定截断拼装而非
  消息数组，无锚点概念；provider 真值已有独立账本。
- **压缩后 Read 状态重放 / reactive 超窗压缩**：请求粒度小，无 provider 超窗错误可捕获。
- **目标续跑消息 reminder 化**：见 2.4。
- **链 journal 重放/断点续跑**（dynamic-workflow 引擎的 amend-resume）：真增量但属链
  执行器核心改造，另立批次。

## 4. 验收

- go 单测：折叠追加/压力触发/熔断/容量护栏/装配断言/防伪转义/token 估算（compact_internal_test.go
  + tokens_test.go + reminder_test.go）；全仓 go test 39 包全绿（含顺手修复的契约测试）。
- vitest 158/158（timeline.ts 新增 history_compacted 通知卡）。
- e2e A74（独立实例 8938，compact_threshold_tokens=10 钳低阈值 + BQ_MOCK_COMPACT 回显）：
  续轮折叠、摘要落库、压缩事件恰 1 条、preserved tail 保留、【历史压缩】环节留痕。

## 5. 顺手项

- 契约测试 parseIDLRoutes 正则补 `api.delete`——a0eb019/cb19ca4 起队列条目/目标撤销
  DELETE 端点入库，旧正则只认 get|post，把已注册路由误报成孤儿（存量失败，非本批次引入）。
