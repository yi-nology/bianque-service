# 控制台可观测性设计（DeepSeek harness 式：token 消耗 / 思维过程 / 调用关系）

日期：2026-09-09　状态：已批准（用户确认"全部实施"）

## 目标

控制台从"能看到执行了什么"升级到"能审计每一步怎么想、花了多少 token、谁调了谁"。
对标 DeepSeek harness 页面的三要素：回答 token 计数、思维链折叠卡、工具调用卡片。

## 决策清单（六项，均已拍板）

1. **reasoning 完整化**：截断 2000 → 16K 字符，加 `iteration` 轮次号，继续内联 `bq_event.payload`，不建新表。
   升级触发条件：真实排障中被截断的思考是关键证据，或需全文检索——届时建 `bq_reasoning` 表，事件里只留引用。
2. **token 汇总走 C2**：`bq_session` 加 `prompt_tokens / completion_tokens / llm_calls` 三列，
   调度进程收到 `llm_usage` 时单行 UPDATE 累加；`duration_ms` 不加列（从 steps 时间戳推导）。
   反悔条件：admin/API 进程也产生 LLM 调用或多调度副本写同一会话时，改 C1 读时聚合。
3. **采集层**：bianque 侧自写 eino `callbacks.Handler`（`internal/llm/obs.go`），**不改 agentkit**。
   `onEnd` 取完整 Message + TokenUsage（含 CachedTokens/ReasoningTokens/FinishReason/request id）；
   归因靠 ctx（session_id/step_id/agent），无归因的调用静默跳过。
4. **事件协议**：新增 `llm_usage`、`text`（agentrun 中间答复转发）两个事件类型；`tool_call` 加 `call_id`，
   `tool_result` 带回 `call_id + latency_ms + ok`。全部走 `pub()`（脱敏→落库拿自增 ID→Broadcast）现有管道。
5. **调用树**：`StepView` 透出 `parent_step_id/seq/depth/started_at/finished_at`（DB 已有列，纯 API 补口）；
   `SessionView` 加 token 三字段。不引入 trace 体系（`Session.TraceID` 维持现状）。
6. **前端**：store 增量累计 usage 切片（绕开 MAX_EVENTS=1000 事后聚合丢数据）；
   `buildRounds` 纯函数把观测事件按 LLM 轮次分组（思考→调用→结果→本轮 token）；
   timeline 支持 parent_step_id 树化；SessionHeader 加 token 栏。聚合逻辑全走纯函数 + vitest。

## 范围外（P2，按需另做）

~~成本估算（需定价表）~~、~~全局思维流独立视图~~——此两项已于同日 P2 批次实施（定价表进
`conf llm.pricing` 落库时计价累加 `cost_usd` 列；思维流为时间线第三视图，buildThoughtStream 纯函数）。
`llm_call_started` 事件经评估不做：每调用多一帧事件噪音大，环节 running 态已足够表达"调用中"。
跨会话思考全文检索仍不做（触发条件见决策 1）。

## 数据流

```
eino callbacks.Handler(onEnd)                 agentrun.OnEvent
  ctx: session/step/agent 归因                   reasoning/text/tool_call/tool_result
      │                                              │
      ▼                                              ▼
  UsageRecord ──► scheduler.PublishUsage        scheduler.OnEvent 转发（call_id 配对/iteration）
      │              │ InsertEvent(llm_usage)        │ InsertEvent(reasoning/text/tool_*)
      │              │ UPDATE bq_session 三列        │
      ▼              ▼                              ▼
                bq_event（append-only，自增游标）
                      │ SSE（命名 event，after 回放 + 1s 兜底轮询）
                      ▼
        前端 applyEvent：usage 切片增量累计 / events → buildRounds + buildTimeline
```

## 涉及文件

- 后端：`internal/llm/obs.go`（新）、`internal/engine/runner/runner.go`（ctx 归因）、
  `internal/engine/eventbus/eventbus.go`（常量）、`internal/engine/scheduler/scheduler.go`+`helpers.go`、
  `internal/model/models.go`、`internal/repo/repo.go`、`main.go`（handler 接线）
- IDL：`idl/bianque.thrift`（StepView/SessionView 扩展）→ `make idl-gen` → views 适配
- 前端：`web/src/types/{api,domain}.ts`、`store/sessionStore.ts`、`utils/{rounds,timeline}.ts`、
  `components/timeline/{EventTimeline,StepNode,ObservationFeed}.tsx`、`components/layout/SessionHeader.tsx`
- 测试：`web/src/utils/{rounds,timeline}.test.ts`、Go 侧 call_id 配对单测

## 已知取舍与风险

- `llm_usage` 事件落库与会话三列累加非同一事务：PublishUsage 先累加列再 pub()（用量已真实发生，
  先记账），进程在两写之间崩溃时汇总列可能略大于事件流 SUM——偏差至多一帧，明细以事件流为准。
- 并行专家（faultChain 4 路）并发 UPDATE 同一 session 行：PG 行锁排队，微秒级，接受。
- thinking 16K 上限 × SSE 回放 500 条的理论帧上界 8MB：实际一轮 thinking 多在 1~4K 字符，接受；
  前端 thinking 保持折叠懒渲染。
