# 对话中断与运行中接管（插入）设计

> 状态：已实施——ErrSteered 原因型取消+摘要带入，e2e 212/212（633649f；2026-09-19 登记复核）

> 日期：2026-09-13。背景：编排层的控制面其实已就位——取消 API（POST /sessions/:id/cancel，internal/service/session_svc.go:156，协作式 ctx 取消贯通 LLM 流/工具/审批等待）与运行中注入排队（pending_input SQL 原子追加 + queued 事件 + 本轮成功收尾自动续跑，session_svc.go:228）都已落地，但两个用户可感缺口把它们锁在引擎里：①前端零入口——web/src 没有任何停止按钮或 cancel 封装，能力闲置；②插入语义残缺——排队消息只能等本轮**自然成功**才被消费，长环节时消息长时间悬挂；用户点停止后 pending_input 既不清空也不消费（气泡永远卡「排队中」，下次注入被静默覆写）。本批次补齐主流对话产品的两个标准动作：**停止**（中断当前编排）与**接管**（插入即中断，新消息立即成为下一轮的 prompt）。

**拍板记录**（2026-09-13）：①插入双轨——默认排队续跑维持现状，另提供显式「立即接管」；②被中断轮的已完成环节产出以摘要带入下一轮；③取消维持仅本副本语义（跨副本 409，YAGNI）。

## 1. 范围与非目标

**做**：
1. 前端停止按钮：暴露既有 cancel API，running 态可一键中断。
2. 「立即接管」：`POST /input` 加 `takeover` 标志——中断当前轮 + 该消息立即开新一轮（取消原因型协作取消，复用自动续跑管线）。
3. 环节摘要带入：被接管轮的已完成环节机械摘要写入 FinalReport，经现有 dialogueHistory 自动进入下一轮 prompt。
4. 修真 bug：停止时清空 pending_input；前端排队气泡补「已取消」「接管中」两个卡死态出口。
5. 竞态加固：HandleTask 认领后「先清 pending_input 再迁 running」，堵接管消息被 μs 级窗口清掉的缝。

**不做**（含理由）：
- 跨副本取消委托：409 提示文案已有（「恢复循环回收」），委托机制复杂度不成比例。
- waiting_approval 态接管：该态本无编排在跑，语义应是「撤审批单 + 开新一轮」，与 running 接管不同管线；先回退排队行为，独立立项。
- 运行中软注入（agent 不中断、ReAct 中途感知新消息）：eino ADK 事件流不支撑 mid-run 注入，改内核不可控。
- 独立 run/turn 实体：轮次边界继续由事件流约定承载（session_created / user_input / continued 标志），本轮不引入新表。

## 2. 语义规则（三条路径）

running 态下用户动作的分流（其余状态行为全部不变）：

| 动作 | 行为 |
|---|---|
| 发送（默认） | 排队：pending_input 追加 + `user_input{queued:true}`，本轮成功收尾后续跑（现状） |
| 发送 + `takeover:true` | 接管：见 §4 管线——中断当前轮，该消息立即成为下一轮 prompt |
| 停止按钮 | 取消（现状 cancel 语义）+ 清空 pending_input，落 cancelled 终态 |

- **接管只对 running 生效**：终态/created/waiting_approval 收到 takeover=true 一律回退现有注入行为（重启/排队），前端无需特判回包。
- **接管失败的优雅降级**：`sched.CancelCause` 未命中句柄（轮次恰在收尾、或他副本）→ 不报错，pending_input 已就位，成功路径的 queuedInput 检查自动续跑——体验降级为「本轮结束后续跑」，前端以回包 `degraded` 标志提示。
- **被接管轮的终局事件**：`session_finished{status:"cancelled", steered:true, continued:true}`——status=cancelled 是诚实标注（这轮确实被打断），前端按 steered 特判渲染「已接管」，不当作失败、不翻会话态。

## 3. API 与数据模型

零新表、零新列、零新端点：

| 位置 | 变更 |
|---|---|
| `idl/session.thrift` InjectInputReq（L75） | 加 `optional bool takeover`（缺省 false = 现状排队） |
| `biz/handler/bianque/bianque_api.go` InjectInput（L97） | 透传 `req.Takeover` |
| `InjectInputView` | 加 `degraded bool`（接管降级为排队时 true，供前端提示） |
| repo | 新增 `SetSessionPendingInput(ctx, db, sessionID, text) (int64, error)`：`UPDATE ... SET pending_input=? WHERE session_id=? AND status='running'`（条件覆写，0 行=会话已不在 running，调用方回退排队） |
| engine | `ErrSteered`（scheduler.go，与 ErrUserCancelled L162 同处定义）；`recovery.go` Cancel（L40）拆出 `CancelCause(sessionID, cause) bool`，原 Cancel 变为 `CancelCause(id, ErrUserCancelled)` 薄壳 |

覆写而非追加的理由：接管消息是下一轮的 prompt 主语，与编排期间既有排队文本合并会产生语无伦次的拼接输入；被覆写的排队文本不丢——`dialogueHistory`（dialogue.go:26-50）读的是 user_input **事件流**而非列，历史上下文仍完整进入下一轮 LLM 面。

## 4. 接管管线

```
SessionSvc.InjectInput(takeover=true, status==running):
  ① repo.SetSessionPendingInput（条件覆写，0 行 → 回退排队路径）
  ② pub user_input{queued:true, takeover:true}          ← SSE 即达前端
  ③ sched.CancelCause(id, ErrSteered)
       命中 → 回包 {status:running, degraded:false}      ← 编排协程异步收尾
       未命中 → 回包 {status:running, degraded:true}     ← 自动续跑兜底

HandleTask 收尾（两个取消检查点同处理，ErrSteered 分支排在 ErrUserCancelled 前）:
  错误路径检查点（scheduler.go:355）/ 成功后检查点（:367）:
    context.Cause(ctx) == ErrSteered →
      detachedCtx: 写 FinalReport = 环节摘要（§5）
      detachedCtx: UpdateSessionStatus(running → created)   ← 只有原编排协程迁移，无双跑窗口
      pub session_finished{status:"cancelled", steered:true, continued:true}
      return "created"
  → dispatcher 300ms 认领 → 下一轮以接管消息为 input、摘要经 dialogueHistory 进 prompt
```

- **与自动续跑同一条管线**：running→created 的迁移只发生在被中断协程自己的收尾里，ClaimPendingSessions 认领前会话不可能被二次执行——沿用 TestMultiTurnQueueAndAutoContinue（scheduler_test.go:495）锁死的双跑守卫。
- **err 与成功路径都覆盖**：接管可能发生在流程报错之前或之后（成功但已取消的对称场景，scheduler.go:367 注释同源），两个检查点都要有 ErrSteered 分支。
- **顺手修**：`SessionSvc.Cancel` 三个分支（created/waiting_approval/running）统一补 `ClearSessionPendingInput`——排队输入仍留在事件流历史里，上下文不丢；前端气泡由 §6 的 dropped 判定翻「已取消」。
- **竞态加固**：HandleTask 认领段现为「迁 running（:186）→注册句柄→清 pending_input（:205）」——running 态成立到清列之间存在窗口，此刻接管覆写的消息会被清掉。调整为**先清后迁**（清列无副作用且 input 已由认领查询捕获，顺序安全）。

## 5. 环节摘要（被接管轮的断点上下文）

detachedCtx 里机械拼接，不调 LLM（收尾路径须快且不引入新失败面）：

- `repo.ListStepsBySession` 取本会话环节，只计 `StatusSucceeded`（statemachine.go:11 起；skipped/rolled_back/rejected 无有效产出，不计入）；
- 每环节一行：`- <AgentSlug>：<ReportJSON.Summary 截 150 字>`；总长截 1200 字；
- 报告体：`## 已按新指令接管\n\n当前编排被用户的新输入中断，已完成环节：\n<摘要>\n\n未完成部分将结合新指令重新评估。`

下一轮零管线改动：dialogueHistory 本就取「上一轮 FinalReport（截 1600 字）」拼接，摘要自动进 prompt。普通取消维持「会话已取消」报告不动——TestCancelDuringAgentRun（scheduler_test.go:362）锁死的语义不松。

## 6. 前端

- **api/sessions.ts**：`cancelSession(id)`；`injectInput(id, text, opts?: {takeover?: boolean})`。
- **Composer**：running 态——输入区左槽出现停止按钮（Popconfirm「停止当前编排？」→ cancelSession）；草稿非空时出现「接管并重启」次要按钮（takeover=true，tooltip「中断当前编排，立即以这条消息开新一轮」）。默认发送仍走排队，placeholder 语义不变（Composer.tsx:30-34）。
- **App.tsx submitInput**（:83-99）：takeover 回包提示「已接管，正在停止当前编排并以新指令重启」；degraded=true 提示「本轮即将结束，消息将在收尾后自动续跑」。
- **timeline.ts / UserMessage.tsx** 排队气泡状态机补两态：
  - `takeover:true` 的 user_input → 金色 Tag「接管中 · 正在停止当前编排」，consumed 判定（timeline.ts:327-333，其后出现更大 id 的 session_created）翻绿不变；
  - `queued && !consumed` 且其后出现 `session_finished{status:"cancelled"}` 而无新 session_created → Tag「已取消」（治停止后气泡永久卡「排队中」）。
- **sessionStore.applyEvent**（:203-262）：payload 带 `steered:true` 的 session_finished 不迁移会话状态（避免 cancelled 闪烁一轮），continued 已有处理复用。

## 7. 测试矩阵

单测：
1. `TestSteerDuringAgentRun`（仿 TestCancelDuringAgentRun 桩）：编排中注入 takeover → 终态 created（非终态）、FinalReport 含环节摘要与 agent slug、session_finished 带 steered+continued、第二轮成功且 prompt 含接管消息与摘要。
2. 接管降级：CancelCause 未命中（收尾竞态桩）→ 不报错，自动续跑消费消息。
3. SetSessionPendingInput 条件性：非 running 会话 0 行。
4. Cancel 清列：排队后取消 → pending_input 空；取消后再注入 → 正常重启。
5. svc 分流：终态/created/waiting_approval + takeover → 回退现状行为。
6. 认领顺序回归：先清后迁后，认领即取消的极端序列不再丢注入（时序桩）。

e2e（scripts/e2e-acceptance.sh，既有 A22=waiting_approval 取消、A23=取消后续跑；编号 A36/A37 已被专家粘性/自动化绑定专家占用，故用 **A38/A39**，且置于脚本末尾——轮询等待会拖慢时间线，不得干扰前置的自动化定时类用例）：
- **A38 运行中接管**：创建会话 → 轮询至 running → POST input takeover → 断言新一轮 succeeded、事件流含 steered 标志、报告含摘要。mock 轮次含真实 MCP 步骤间隙，窗口可轮询；标注 flaky 风险，失败以单测 1/2 为准据。
- **A39 running 中停止**：轮询至 running → cancel → 终态 cancelled + pending_input 清空 + 无幽灵续跑。

## 8. 风险与兼容

- **接管瞬间与轮次收尾竞态**：三态收敛都安全——CancelCause 命中=接管管线；未命中=自动续跑兜底；会话已终态=注入路径自然走重启。无任何路径产生双跑（迁移唯一执行者是原编排协程，或 created 态被 dispatcher 条件认领）。
- **LLM/工具收尾延迟**：CancelCause 触发后当前调用需数秒观察 ctx 中止，接管消息的「已接管」反馈即刻（②事件），新一轮 session_created 稍后到达——前端心电等待动画（EventTimeline 轮次边界空窗）天然覆盖。
- **存量行为零变化**：takeover 缺省 false；无排队路径、无接管路径、无取消路径的行为与今天逐字节一致（除 Cancel 补清 pending_input——该列本就只能被覆写，清空是收敛而非破坏）。
- **契约**：InjectInputReq 加 optional 字段向后兼容；无新端点、无 register.go 追加坑；IDL 冻结面仅扩不破。
