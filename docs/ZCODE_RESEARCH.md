# ZCode 对话中断/中断继续/思考 实现原理挖掘

> 挖掘时间：2026-09-21。对象：本机 ZCode 桌面版产物 `/Applications/ZCode.app/Contents/Resources/glm/zcode.cjs`（11.4MB 混淆 JS bundle，标识符混淆但字符串字面量与 `a(fn,"函数名")` 注解保留；偏移量为文件内字节位置）。
> 方法：关键词上下文窗口截取（node 脚本批量提取）+ 三路并行子代理分头挖掘，关键结论已抽查验证。
> 用途：作为对话引擎改进规划（`docs/CONVERSATION_UPLIFT_SPEC.md`）的对标事实源。ZCode 与扁鹊同构面：turn 生命周期状态机、会话持久化、SSE/流式下发、思维链展示。

## 0. 总体架构

- **内核形态**：Electron 宿主 + `zcode.cjs` 后端 agent 内核，宿主经 v4 协议（RPC + 事件流）驱动内核；TUI 字符串在内核里但按键解析在宿主层。
- **持久化真相源**：`~/.zcode/cli/db/db.sqlite`（约 2.6GB），表 `session/message/part/session_entry/session_input/session_target/todo/permission/turn_usage/tool_usage/model_usage/workflow_*`。
- **rollout/ 目录只是模型 IO 调试日志**（`model-io-sess_<uuid>.jsonl`，每行一次完整模型请求/响应；64MB 单文件上限 ×3 个轮转），不是恢复真相源。
- **三大机制都挂在同一台 turn 状态机上**：`turn.started → turn.steerQueued/steerDrained → turn.completed/turn.failed`，事件经 `appendEvent` 落库并广播（`session.created / session.resumed / part.delta / permission.requested / turn.terminal …`）。

## 1. 中断（Esc 打断运行中的 turn）

### 1.1 调用链

```
宿主捕获 Esc → v4 协议 RPC "session/stop"
  → stopSession：activeAbortController.abort(new Error("ZCode Protocol session stopped"))
  → stopActiveForegroundExecution({expectedForegroundExecutionId, reason})
      → 校验 expectedForegroundExecutionId，不匹配抛 guard.stopTargetChanged（防误停新 turn）
      → controller.abort(reason)   ← 真正的取消原点
  → turnAbortSignal（createTurnAbortScope 从父信号派生）级联到模型流与工具
```

- turn 启动时经 `createTurnAbortScope` 派生 turn 级信号；循环各检查点 `throwIfTurnAborted` 抛 `TurnCancelled`（`recoverable:true` 的可恢复错误）。
- `isTurnCancellationError` 沿 cause 链（≤6 层）识别 `TurnCancelled / MODEL_REQUEST_CANCELLED / ABORT_ERR / AbortError`，统一判为取消。
- 另有 `preemptActiveTurnAndWait`：stop 后 25ms 轮询等会话空闲（5s 超时），供"startNow/接管"类操作抢占当前 turn。

### 1.2 abort 之后的收尾（两条资产线）

**模型流**：
- 已流出的半截推理/文本经 `persistCancelledStreamSnapshot` 落库为该 assistant 消息的 parts，**并回灌进后续请求历史**（保证上下文连贯）。
- 消息以 `error:{turnResult:"cancelled"}` 收尾持久化。
- **用户中断优先于断流恢复**：`recoverFromModelFailure` 首行 `if (turnAbortSignal.aborted) return false`——Esc 触发的 abort 不会误触发 SSE 断流重连（那是另一条 provider 断流路径，走 anchor 锚点 + `StreamRecoveryTailDiscarded` 事件 + discardedReasoningBytes 字节审计）。

**工具**：
- 未执行完的流式工具标记 `tool_cancelled`/`tool_abandoned` + blockedReason，`Promise.allSettled` 等待收尾。
- 运行中的 bash 走进程树终止：SIGTERM → **5 秒后 SIGKILL 兜底**；结果文本追加 `<error>Command was aborted before completion</error>`。

### 1.3 终态表达与持久化

| 层 | 表达 |
|---|---|
| turn 事件 | `TurnComplete{resultType:"cancelled"}`（区别于 `TurnError`） |
| 协议/遥测 | `turn.terminal status:"interrupted"` + `errorCode:"USER_INTERRUPT"` + `"User stopped generation"` |
| TUI 投影 | `completedInterrupted`，关停全部流式行，`canStop:false` |
| SQLite | `turn_usage/tool_usage/model_usage` 的 `cancelled_by_user` 列置 1（check 约束 0/1） |

三个易混的 "interrupted"（相互独立）：用户中断（上述）、断流恢复的尾部丢弃（`closeStreamingRows("interrupted")`）、压缩中断（compaction terminal 枚举）。

### 1.4 中断的连带行为

- **排队输入不自动续跑**：中断后 steer 队列 `autoDrain:false, pauseReason:"stopped"`；guide 类插话降级为 queue（`guide.turnInterrupted`）。
- 明确移除队列项发 `turn.steerDiscarded{reason:"user_removed"}`。
- CLI 进程的 SIGINT/Ctrl+C 是**另一条路径**（`registerCliShutdownHandlers`：SIGINT/SIGTERM/SIGHUP → 顶层 abort + 2s cleanup 超时 + 1s watchdog，退出码 130/143）——进程退出，不是打断 turn。无"双击 Esc"特殊逻辑。

## 2. 中断继续（三层机制）

### 2.1 steer 插话队列（运行中输入不丢）

**准入**：`CommandInbox` 每会话单调 `admissionSeq` + 去重（inFlight/lookupExact）；投递方式 `requested/admitted ∈ [auto, startNow, queue, guide]` + 降级 `fallbackReasonCode`——空闲时 auto=startNow 立即开新 turn，turn 运行中入队。**准入即持久化**到 SQLite `session_input` 表（delivery/admitted_sequence/promoted_message_id/status ∈ admitted|promoted|cancelled|discarded|failed，索引 (session_id, admitted_sequence)）。

**入队**（`steerTurn`）：校验失败走 `rejectTurnSteer`，reason 枚举 `empty_input / input_too_large / no_active_turn / expected_turn_mismatch / turn_not_steerable`；通过则进 `pendingInputs` 并发 `turn.steerQueued{pendingInputId, input, targetTurnId, queueLength, …}`。dispatch 状态机 `admitted→queued→reserved→promoting→drained`，每次变更广播 `TurnSteerDispatchChanged{pendingInputId, reservationId?, state}`。

**注入时机——下一次模型请求构建前，不是 turn 结束**：turn 循环每次构建请求前查 `hasInlineGuidePendingInput`，命中则 `drainPendingInput` 取队头 guide 项 → 加载附件 → `messageHistory.addEntries + persistUserPrompt` **写成一条真实 user 消息**追加到对话流尾部 → 发 `turn.steerDrained{pendingInputIds, injectedMessageIds, drainedInputs[]}`；日志专门校验 `drainedInputVisibleAtTail`（注入消息位于 messages 尾部）。TUI 提示语即 "Submitted after the next tool call."。

- steer 状态：`steering`=已入队待注入当前 turn；`guided`=已注入；`fellBack`=降级为 queue。
- 队列管理：`reorderQueueItem / deleteQueueItem / setAutoDrain` CLI 命令；重排发 `turn.steerReordered{orderedPendingInputIds}`。
- turn 结束后队列项提升为新 turn 首条消息：`SessionInputPromoted{pendingInputId, sourceCommandId, messageId}`，DB 行 `promoted_message_id` 回填。
- **重启时全部 discarded**：`discardPersistedPendingSteerInputs` 把 admitted 行 settle 为 `{status:"discarded", reason:"session_resumed"}`——插话不跨重启存活。

### 2.2 goal-continuation 自动续跑

- **触发**：`runActiveTargetContinuationLoop` 在"turn 空闲 + session_target 仍 active + 非计划模式"时启动；带目标的用户 prompt 的 turn 结束后（trigger "user-prompt"）与后台任务批处理后两种入口。
- **注入形式**：以 **model-only 合成 user 消息**开新 turn，文本 = `<system-reminder source="goal-continuation">Continue working toward the active session goal.` + verifier 的 Reason/Next action + `<untrusted_objective>` 包裹的用户目标 + 预算块（Time spent / Tokens used / Token budget / Tokens remaining）+ "Avoid repeating work that is already done..."。消息 source=`target_continuation`，按真实用户输入语义参与投影。
- **防循环靠验证器而非次数上限**：每轮先过**完成验证器**——独立模型调用（`operation:"goal_completion_verification"`，调工具会被拒绝），返回 `{passed, reason, nextAction}`：
  - passed → skipped_complete 停；
  - nextAction 为空 → skipped_no_next_action 停；
  - 验证期间目标失活 → skipped_inactive_after_verification；
  - 后台任务运行中 → deferred_background_running；
  - 验证请求失败 → failed_closed（按未完成处理）。
- **预算记账**：startTargetRun/heartbeat/accountTargetUsage 按 turn 累加 tokensUsed/timeUsed，直接反馈进续跑 prompt 的预算块（tokenBudget 可 null=不限）。
- 迭代号 `goalIteration` 每遇 goal-continuation 消息 +1，用于显示与 todo 分组；循环本身无硬性次数上限。

### 2.3 会话恢复（重启 resume）

`resumeFromStore` 流程：

1. `hydrateMessageHistoryFromSession` 回放消息/附件/工具部件：completed→正常还原；error→用持久化的错误；**既无输出也无错误的（被中断的）→ 计入 `interruptedToolCount`，并合成占位结果 `[Tool execution was interrupted before resume]` 喂回历史**。
2. `recoveredCompactTimelineCount` 还原压缩时间线（压缩历史也持久化）。
3. 丢弃未消费 steer 队列（见 2.1）。
4. `injectTargetStateIntoMessageHistory` 追加 `resume_goal_state` 提醒（"当前会话目标状态已从存储恢复…不要在没有真实证据时标记目标完成"）。
5. 发 `session.resumed{directory, interruptedToolCount, messageCount, partCount, recoveredCompactTimelineCount, resumedTarget}` 事件，跑 resume 钩子。

**半截 turn 的归宿**：非 goal 的普通 turn 不重跑也不标 failed——被中断工具以占位结果如实呈现为"被打断"；goal 则在中断时置 paused、resume 后 `activatePausedTargetAfterResume` 重新进入 2.2 续跑循环。

## 3. 思考（reasoning/thinking）

### 3.1 上游归一层

所有供应商的思维链最终归一为 AI SDK 内部 chunk 流 `reasoning-start / reasoning-delta / reasoning-end`，再聚合成 part `{type:"reasoning", text, state}`：

| 供应商 | 解析 | 回放 | 备注 |
|---|---|---|---|
| GLM/OpenAI 兼容 | `message.reasoning_content ?? message.reasoning`（非流式+流式同源） | 打包回 `reasoning_content` 数组 | 流式固定单 id `"reasoning-0"`，**正文/工具调用一开始即 reasoning-end**→呈前置思考，不支持块间交错 |
| Anthropic | `content_block_start` 的 thinking/redacted_thinking + thinking_delta + signature_delta | `{type:"thinking", thinking, signature}`；**无 signature 且非 redacted 的块剔除**（防伪造） | redacted 走 providerMetadata |
| OpenAI Responses | reasoning item（`encrypted_content` + summary[]），`reasoning_summary_part.added/delta` 拆多段，id=`${item_id}:${summary_index}` | 服务端已存 reasoning 时可跳过回传 | 加密内容 providerMetadata 回传 |

无 `<think>` 标签兜底解析（仅标题生成时用正则剥离思维链）。

### 3.2 流式管线与渲染

- 协议事件 `part.started/part.delta/part.upserted/part.removed`；reasoning 增量靠 `part.delta{field:"reasoning", delta}`，partId 定位、无 index。
- 客户端行 `kind:"reasoning"`，state 三态 `streaming/complete/interrupted`；`durationMs` 为行级 `endedAt-startedAt`（非逐 delta 累加）。
- 无 parts 元数据时 fallback 排序固定：思考 → 工具调用 → 正文；相邻同类型 part 合并。
- UI 字符串：`Thought/Thinking...`（中文"思考/思考中..."）；被剥离推理占位 `[Thinking removed]`。

### 3.3 持久化与统计

- reasoning part 以 JSON 存 `part.data`（无独立列），回放与流式走同一 reducer 重建。
- `discardedReasoningBytes` = 本轮 attempt 收到的 reasoning 字节累计（TextEncoder 字节数），流失败重试时作为丢弃尾部随 `StreamRecoveryTailDiscarded` 落审计。
- usage 另有 `reasoningTokens` 统计。

### 3.4 开关与参数映射

- 会话级 `session/setThoughtLevel`：`thoughtLevel{enabled, current, defaultLevel, available}`；模型选择串内嵌级别 `provider/model$level`；特殊值 `off/nothink` 关闭（GLM-5 系列有旧级别 nothink→off 兼容映射）。
- Anthropic：`thinking:{type:"enabled",budget_tokens}`（无预算兜底 1024，同时剥 temperature/topK/topP，`max_tokens=budget+其余`）。
- OpenAI：`reasoningEffort ∈ [none,minimal,low,medium,high,xhigh] → reasoning:{effort,summary}`，推理模型同样剥采样参数。
- 遥测：`zcode.model_call.reasoning_requested_state/control/level/budget_tokens`。

### 3.5 压缩中的 thinking

- ZCode 自身 compaction 把 reasoning 文本计入 token 估算；总结后思维链随消息移出活跃上下文（保留 preservedSegment/tail）。
- Anthropic 原生策略 `clear_thinking_20251015 {keep:"all"|{thinking_turns:n}}` 可由 provider 侧按"保留最近 N 轮 thinking"清除。

## 4. 对扁鹊的映射速查

| ZCode 机制 | 扁鹊现状 | 差距定性 |
|---|---|---|
| session_input 表逐条队列 + admissionSeq + 逐条状态 | pending_input 单列 `\n` 拼接伪队列 | 结构性差距，见规划 §P1-1 |
| 注入时机=下一次模型请求边界 | 注入时机=本轮成功收尾后开新轮（takeover=硬中断重启） | 语义不同，扁鹊编排环节边界是天然注入点，见规划 §P1-2 |
| 被中断工具占位结果 `[Tool execution was interrupted before resume]` | 无——取消即 ctx 硬中止，环节 degradedReport，LLM 不知道工具被取消 | 见规划 §P1-3 |
| cancelled_by_user 落库计量 | 有取消终态与事件，无专门计量列 | 低优 |
| 用户中断优先于断流恢复 | 无断流恢复层（单次请求失败即环节失败重试） | 不适用/低优 |
| 续跑预算块 + 无工具权限完成验证器 | 排队续跑无上限、每轮重置墙钟；judge 角色已有可复用 | 见规划 §P1-4 |
| goal-continuation 目标驻留模式 | automation 是定时触发，无"长目标驻留直到完成" | 产品级新能力，见规划 §P3-1 |
| thinking 开关/effort 透传 | 只有 deep/fast 模型分档路由，无 per-request reasoning 参数 | 见规划 §P2-3 |
| reasoning part 持久化+行级状态机 | reasoning 事件直发时间线（16K 截断），无 part 状态机 | 形态差异，扁鹊事件流已够用 |
| 前端 reasoning_tokens | 后端 llm_usage 已带 reasoning_tokens，前端不聚合 | 见规划 §P2-2 |
| expectedForegroundExecutionId 防误停 | 认领后注册取消句柄 + 条件迁移防重入（等价防线已有） | 已覆盖 |
| 跨副本取消 | 取消仅本副本生效（cancels map 进程内），恢复循环 30 分钟兜底 | 扁鹊特有差距，见规划 §P2-1 |
