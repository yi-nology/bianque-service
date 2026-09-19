# 工具调用身份一致性守卫（IdentityGuard）与 OTel 被动观测面设计

> 状态：已实施——身份守卫 M1–M3 + OTel 被动观测面（2026-09-19 登记复核）

> 日期：2026-09-15。背景：工具/skill 调用的观测链路（reasoning/tool_call/tool_result 事件 + toolPairer 配对 + 时间线渲染）已建成，但存在两类未闭合的风险：①**配对可信度**——eino ToolsNode 默认**并行执行**同名工具调用（eino v0.9.18 `tool_node.go:210`），而 agentrun 事件流不透传原生调用 ID，`toolPairer` 只能按工具名 FIFO 猜配对（`scheduler/helpers.go:14` 已知边界），同轮并行调用返回乱序时**观测面会把 B 的结果挂到 A 的声明上**；②**内容身份**——`use_skill` 的出参不回显解析后的技能名与校验和（`agentkit/skill/decision.go` `useSkillOut` 只有 content/description/error），「声明加载 A、实际返回 B 正文」**没有任何检测点**。本设计把「说是 A 实际是 B」拆成三个不同层次的问题，分别给出检测点与响应：先把观测修到可信（否则守卫自己就是假告警源），再加内容身份自证与热路径守卫，最后补 OTel 被动观测面与告警中断链。

**用户诉求原文**：OTel 被动检查等监控都加上；如果发现「说调用 skill A 但实际调用 skill B」，立刻告警、中断本次调用。

---

## 1. 问题分层：「说 A 实际 B」的三种形态

三类错配的根源、检测点、危害完全不同，必须分开对待：

| 形态 | 本质 | 现状 | 危害 |
|---|---|---|---|
| **M1 配对换位** | 声明 A、执行也是 A，但**观测层**把 B 的结果配给了 A 的声明 | toolPairer FIFO 猜配对 + eino 并行执行，乱序即换位；同 `call_id` 复用无防护 | 观测/审计/时间线展示**张冠李戴**——这是「假告警」之源，也可能让真实异常被淹没 |
| **M2 内容身份漂移** | 声明加载 A（或其别名），运行时实际 Resolve/返回的是 B 的正文 | **零检测**：useSkillOut 不回显 name/checksum；别名表懒扫描后无失效机制（pack 重载后 stale alias 可指向已变更内容）；Skill 有 Checksum 但没人验 | 真实完整性违规：错误方法论喂给 LLM，产出错误结论且**无迹可查** |
| **M3 意图-行动错位** | 思维流/文本声称用 A，实际 tool_call 参数写 B（幻觉或提示词注入的行为表现） | 零检测；且语义级比对是模糊判断 | 与 M2 的危害汇合——**无论模型嘴上说什么，最终喂进上下文的内容以 M2 的内容校验兜住**，M3 不单独做自动检测（见 §2 非目标） |

**核心洞察**：M3 的字面检测（文本语义 vs 参数一致性）需要 LLM 仲裁，成本与误报率都不可接受；但它的**危害实质**是「错误内容进入上下文」——这正是 M2 内容校验覆盖的。所以检测重心放在**内容自证**上：不猜模型意图，验证落盘事实。

## 2. 范围与非目标

**做**：
1. **P0 调用 ID 透传**（agentkit）：agentrun.Event 加 `CallID`，从 eino 消息的原生 `ToolCallID` 回填；bianque toolPairer 从 FIFO 猜配对升级为 CallID 直配。修 M1。
2. **P1 use_skill 结果自证**（agentkit）：useSkillOut 回显 `name`（解析后规范名）/`version`/`checksum`；Resolve 后库内一致性断言；别名命中时回显 `requested` 原始名。给 M2 提供验证锚点。
3. **P2 身份守卫装饰器**（bianque）：`WithIdentityGate` 照 timeoutTool/WithAuditGate 范式包裹工具调用，**同步**校验 use_skill 结果身份；违规即「立刻中断本次调用」（返回错误给 agent）或升级为整环中断（cancel runCtx）。修 M2 的响应面。
4. **P3 OTel 被动观测面**：OTel SDK + OTLP exporter，session → step → iteration → tool_call 四级 span，身份属性全集（declared/actual/checksum/verdict）；进程内被动 watcher 订阅 eventbus 校验配对不变量。观测与告警，不在热路径裁决。
5. **P4 告警与中断链**：新事件 `tool_identity_violation`、时间线违规卡、复用 Notify（wecom/dingtalk/feishu）推群、abort_step 收敛 needs_review。
6. **静态防线**：toolsFor 跨 server 工具重名检测（MCP 池按 server 名去重、**工具名跨 server 重名无消解**——两个 server 暴露同名工具时 eino 按名分发存在歧义），发现即 `mcp_pool_error` 告警。

**不做**（含理由）：
- **M3 文本-参数语义比对**：LLM 仲裁成本/误报与「全量 LLM 审查」同构（操作审计门 spec 已论证过否决理由）；内容校验已兜住危害实质。OTel span 里 declared/actual 并排留痕，人工审计一眼可见，不做自动裁决。
- **异步事后取消**：「中断」只在两个同步点发生（守卫拒绝本次调用 / 调度器收到违规裁决 cancel runCtx）。不做「事件发出去之后另起协程杀会话」——时序不可控且与恢复循环竞态。
- **独立告警存储/告警平台对接**：告警即事件（bq_event 同源）+ Notify 推送；OTel 后端侧的告警规则（如 span 异常率）由部署侧 collector/后端配置，仓内只保证属性完整。
- **MCP 工具结果的内容校验**：MCP 工具返回值无统一身份契约（不像 use_skill 有 frontmatter/checksum），一期只做 server 归属的静态检测，不做逐结果验证。

## 3. 核心语义

1. **观测先于检测**：P0 不修，M2 的检测在并行场景下自身会误报（配错对→误判内容不一致），守卫上线即噪音源。顺序强制：P0 → P1 → P2 → P3/P4。
2. **身份锚点 = 内容自证**：可信的不是「事件顺序」而是「结果内容自报的身份 + 校验和」。use_skill 结果必须携带 `name/version/checksum`，守卫比对请求名与结果名。
3. **中断在执行边界同步完成**：fail_call=守卫直接返回错误（agent 看到明确违规话术，可自纠换技能）；abort_step=调度器取消 runCtx，整个环节强制收敛（复用 StepTimeout 的收敛语义，needs_review）。分级响应，conf 可配。
4. **被动面与主动面分离**：OTel span/watcher 只记录与告警，绝不裁决；热路径裁决只在 IdentityGuard。
5. **告警即事件**：违规留痕走 eventbus 单源双写（bq_event+SSE），与操作审计门同一哲学——审计上答得了「哪次调用、声明什么、实际什么、谁拦的、什么动作」。

## 4. 架构与数据流

```
LLM ReAct 轮次
  │ assistant message (tool_calls: id, name, args)
  ▼
agentrun drain（agentkit）── Event{CallID=native id, Type, Tool, Args, Text}   ← P0
  │
  ▼ 同步回调 OnEvent（scheduler/steps.go）
  │  声明点：pairer.call(CallID, tool, args) → call_id（CallID 直配，FIFO 仅兜底）
  │  发布 tool_call 事件 + 开启 tool_call span（OTel）
  ▼
eino ToolsNode 并行执行 ──► IdentityGuard 装饰器（最内层，P2）
  │                            ├─ use_skill：解析结果 JSON，验 name/checksum
  │                            ├─ 通过 → 原样放行（verdict=ok 记入 ctx recorder）
  │                            └─ 违规 → fail_call：返回错误「身份校验失败：请求A 实得B(checksum …)」
  │                                     + recorder 记 verdict=mismatch（调度器读后可 abort_step）
  ▼
tool 角色消息回填（CallID=native ToolCallID）
  ▼
OnEvent 结果点：pairer.result(CallID) → 配对 + 耗时 + verdict
  │  ├─ 发布 tool_result 事件（payload 增 identity{verdict, declared, actual}）
  │  ├─ verdict=mismatch 且策略=abort_step → cancel runCtx → 环节收敛 needs_review
  │  ├─ 发布 tool_identity_violation 事件（level=error）+ Notify 推群
  │  └─ 结束 tool_call span（属性：declared/actual/checksum/verdict/latency）
  ▼
被动 watcher（进程内，订阅同一 eventbus）
   ├─ INV1 环节收口时 open 调用非空 → 声明未执行（pairing_leak 告警）
   ├─ INV2 同 call_id 二次配对 → 重复结果告警
   └─ INV3 use_skill 结果 checksum 抽验（对 skills 库重算）
```

## 5. P0：调用 ID 透传（agentkit/agentrun）

**现状**：`agentrun.go` drain 循环里，assistant 消息的 `tc.ID` 只被收进局部 `toolCalled` map 用于回填工具名，Event 结构体（`agentrun.go:60`）不带 ID；tool 角色消息的 `mv.Message.ToolCallID` 同样只用于查名。

**改动**（小而根本）：

```go
// Event 增加字段：
type Event struct {
    Type   string
    CallID string // 原生 tool_call ID（assistant 声明的 tc.ID / tool 消息的 ToolCallID）
    // ... 其余不变
}
```

- `EventToolCall` 发射点：`CallID: tc.ID`；`EventToolResult` 发射点：`CallID: mv.Message.ToolCallID`。
- 版本节奏：agentkit 一次发版（P0+P1 同包，v0.9.8），bianque 升 require（本地 replace 检出，实弹回归后推送）。

**bianque 侧（scheduler/helpers.go）**：toolPairer 从「按工具名 FIFO 队列」升级为「CallID 直配」：

```go
// call：以原生 CallID 为 key 登记（id, tool, start）；CallID 为空（旧路径/异常）退 FIFO。
// result：按 CallID 直取；未命中退 FIFO 兜底并计数（退化为可观测）。
```

`call_id` 事件字段语义不变（仍是对外暴露的 `t1/t2...` 短 ID），内部映射 native ID；轮次分组（counted 去重）逻辑不动。原注释里「根治需 agentrun.Event 透传 ToolCallID」就此关账。

## 6. P1：use_skill 结果自证（agentkit/skill）

**现状**：`useSkillOut{Content, Description, Error}` 不回显身份；`Skill` 结构体已有 `Name/Version/Checksum`（sha256 前 8 字节）但没到出参。

**改动**：

```go
type useSkillOut struct {
    Name        string `json:"name,omitempty"`        // 解析后规范引用名（新）
    Requested   string `json:"requested,omitempty"`   // 模型原始入参（别名命中时 ≠ name，新）
    Version     string `json:"version,omitempty"`     // frontmatter version（新）
    Checksum    string `json:"checksum,omitempty"`    // sha256[:8]，内容身份锚点（新）
    Content     string `json:"content,omitempty"`
    Description string `json:"description,omitempty"`
    Error       string `json:"error,omitempty"`
}
```

- 闭包内 Resolve 成功后回填四字段；`Resolve` 返回的 `s.Name != name`（库内不一致，理论上不该发生）按错误处理——自证从源头成立。
- **别名失效修复（顺带）**：`FileProvider.aliases` 懒扫描后永驻（`scanAliases` 无失效点），pack reload 换内容后 stale alias 把展示名解析到旧规范名。`Library.Reload`（若经 FileProvider 则暴露 `InvalidateAliases()`）后置失效；bianque 的 reload 热替换路径调用。
- 线缆兼容：新增字段全 `omitempty`，前端/consumer 无感。

## 7. P2：IdentityGuard 装饰器（bianque/runner）

**位置**：装饰链**最内层**（先于 timeout/auditGate/budget/redact 包裹——必须在输出被截断/落盘/掩码**之前**看到完整结果才能验 checksum）。`runner.go toolsFor` 组装序变为：

```go
wrapped := WithIdentityGate(it, gate)          // 新：最内层
wrapped = WithTimeoutFor(r.toolTimeout, wrapped)
wrapped = WithAuditGate(...)                   // 审计门语义不变
wrapped = WithOutputBudget(...)                // 溢出落盘不再破坏身份校验
wrapped = WithRedactMask(...)                  // 掩码不参与校验
```

**校验逻辑**（一期只对 `use_skill`）：

1. Invoke 时解析 args 得 `requested`；
2. 执行内层工具，解析结果 JSON 得 `name/checksum`（P1 契约；解析失败=旧契约，verdict=unknown 不拦截——版本兼容窗口）；
3. `requested` 经别名归一化后与 `name` 比对（守卫侧用同一 AliasResolver，不重复实现）；checksum 与 skills 库该技能现值比对（防「结果对、内容被换」）；
4. 不一致 → **violation**：
   - `fail_call`（默认）：同步返回错误，agent 收到「身份校验失败：请求 %s 实得 %s（checksum %s）——请改用清单内技能重试」，本次调用即被中断；
   - `abort_step`：同样返回错误，**并**经 per-Run 注入的回调通知调度器 cancel runCtx（构造时闭包传入，照 WithAuditGate 的 emit 回调范式）——整个环节收敛 needs_review（复用 StepTimeout 收敛路径与话术模板，原因=identity_violation）。

**分级默认**（conf 可配，§10）：`content_checksum_mismatch → abort_step`（不可自纠的完整性违规，内容已被污染宁可整环重来）；`name_mismatch → fail_call`（可自纠，模型换个名字再调）。

## 8. P3：OTel 被动观测面

**解读**：用户所指「optl」= OpenTelemetry。定位是**被动面**：span 只记录，告警规则由后端配置；仓内保证属性完整与层级正确。

**装配**（bianque `cmd`/`internal/obs`）：

- OTel SDK + OTLP exporter（gRPC），conf 驱动（§10）；`enable=false` 或 `endpoint=""` 时不装 SDK、零开销（noop TracerProvider）。
- Resource：`service.name=bianque`、`service.version`（构建注入）。

**span 层级**（一次会话一条 trace）：

```
session(span) 
└─ step(agent, attrs: agent_slug, depth, step_id)
   └─ iteration(attrs: round)
      ├─ llm(attrs: model, usage_*)        ← 沿用 obsx.TracingHandler 语义，二期接 OTLP
      └─ tool_call(attrs: ↓)
```

**tool_call span 身份属性全集**（检测面与后端告警的契约，属性名即契约）：

| 属性 | 来源 | 说明 |
|---|---|---|
| `bq.call_id` | pairer | 对外短 ID（t1…） |
| `bq.call.native_id` | P0 CallID | 原生 ID |
| `bq.tool.declared` | tool_call 事件 | 声明工具名 |
| `bq.tool.server` | ToolSpec | MCP 归属（use_skill 为 builtin） |
| `bq.tool.actual` | tool_result | 实际执行工具名（CallID 直配后应恒等 declared，不等=M1 级异常） |
| `bq.args.digest` | sha256[:16] | 参数指纹（并行同名调用在后端可分） |
| `bq.skill.requested` | use_skill args | 模型原始入参 |
| `bq.skill.resolved` | use_skill result | 解析后规范名 |
| `bq.skill.checksum` | result | 内容校验和 |
| `bq.identity.verdict` | guard | ok / name_mismatch / checksum_mismatch / unknown |
| `bq.violation.action` | conf | fail_call / abort_step（违规时） |
| `latency_ms` / `status` | pairer | 沿用现有耗时 |

**span 生命周期**：声明点开启（steps.go OnEvent tool_call 分支），结果点补属性后结束——与 pairer 同生命周期，无额外并发结构。执行侧装饰器不建 span（它拿不到 CallID），verdict 经 ctx recorder 回流到结果点并入 span—— recorder 以 `args digest` 为 key 关联（同轮同名同参并行调用会互相覆盖，**已知边界**：verdict 相同无影响，不同时以先到为准并计数）。

**进程内 watcher**：订阅 eventbus（与 repo writer/SSE 同范式），跑 §4 的 INV1–INV3；只发告警事件（`pairing_leak`/`duplicate_result`），不参与裁决。INV3 checksum 抽验按采样（默认 100%，量小）。

## 9. P4：告警与中断链

1. **新事件** `tool_identity_violation`（level=error，eventbus 词表收编）：

   ```
   payload: { agent, tool: use_skill, call_id, violation: name_mismatch|checksum_mismatch,
              declared/requested, actual/resolved, checksum, action: fail_call|abort_step,
              session_converged: bool }
   ```

2. **时间线**：违规卡（红色，复用告警卡/NoticeNode error 形态），展示「声明 A → 实得 B + checksum + 已采取动作」；SSE 透传零改动（type 透传）。
3. **IM 推送**：复用 Notify（`internal/conf/config.go:177`，wecom/dingtalk/feishu/raw），违规即推群，文案含 session/case 回链（BaseURL 拼接，照审批回链范式）。
4. **中断语义汇总**：fail_call=本次工具调用失败（agent 可自纠，环节继续）；abort_step=runCtx cancel → 环节失败收敛 → 降级占位/needs_review（恢复循环既有路径收敛会话，无新机制）。
5. **审计可答**：结合 `operation_audited`，任一次违规可完整回答「谁声明、声明什么、实际什么、checksum 多少、守卫谁裁的、采取什么动作、会话收敛到哪」。

## 10. 数据模型与配置

| 位置 | 变更 |
|---|---|
| `internal/conf/config.go` | 增 `OTel{Enable bool, Endpoint string, SampleRatio float64, Insecure bool}`（默认关）与 `IdentityGuard{Enable bool(默认true), OnNameMismatch string(fail_call), OnChecksumMismatch string(abort_step), Watchdog bool(默认true)}` |
| `etc/config-*.yaml` | 三份配置同步示例段（注释默认值） |
| `internal/engine/eventbus/eventbus.go` | 词表增 `EventToolIdentityViolation = "tool_identity_violation"` |
| `idl/` | **无变更**（事件走 SSE 透传，无新 REST 端点；审计查询走既有 `/api/v1/audit` type 前缀过滤） |
| agentkit（v0.9.8） | agentrun.Event.CallID；useSkillOut 四字段；FileProvider.InvalidateAliases() |

无新表、无迁移——留痕全部走 bq_event 单源。

## 11. e2e 与验收

| 用例 | 场景 | 断言 |
|---|---|---|
| E-1 | mock 一次声明两个 use_skill（A、B）并行 | 事件 call_id 与结果一一对应；`bq.call.native_id` 非空；乱序注入（夹具延迟）下配对仍正确 |
| E-2 | 测试 provider 返回错内容（请求 A 返 B 正文） | `tool_identity_violation` 事件；fail_call 错误回灌进 ReAct；verdict=name_mismatch |
| E-3 | 同上但 on_checksum_mismatch=abort_step | runCtx 取消；环节收敛 needs_review；会话恢复循环正常收口；Notify 收到推送（httptest 服务端断言） |
| E-4 | 夹具声明后不产生结果（工具挂起超时） | watcher INV1 `pairing_leak` 告警事件；open 队列收敛 |
| E-5 | OTel endpoint 指向进程内 collector（goleak+内存 exporter） | span 树层级正确；身份属性全集存在；verdict=ok/mismatch 两态 |
| E-6 | 双 server 暴露同名工具 | toolsFor 检测到 → `mcp_pool_error` 告警；消解确定性的（先到者）且留痕 |
| E-7 | 别名失效回归：reload 换内容后按 Title 加载 | alias 表已失效，解析到新规范名；requested≠name 时自证字段正确 |

存量回归：e2e 全量（现 253+）必须全绿——tool_call/tool_result 事件线缆格式不变（payload 只增不改），前端零适配；toolPairer 升级后 A 系列配对断言照旧。

## 12. 待拍板

1. **违规分级默认值**：本设计按「checksum 不一致→abort_step、名字不一致→fail_call」提案；若倾向全部 fail_call（更少中断、更多自纠），改 conf 默认即可，机制无差。
2. **OTel 默认开关**：默认关（无 collector 部署时空转浪费）；若目标部署已有 collector，可默认开+endpoint 必填。
3. **M3 是否立项**：本设计列非目标（§2）；若用户坚持要文本-参数自动比对，需单独评估 LLM 仲裁插件的成本/误报预算（复用操作审计门的「只升不降」插件骨架）。
4. **llm span 接 OTLP 的时机**：一期只做 tool_call 层（检测面依赖）；LLM 调用 span 沿用 obsx logx 面，二期统一。

## 13. 风险与边界

- **recorder 以 args digest 关联的覆盖边界**（§8）：同轮同名同参并行调用的 verdict 可能互相覆盖——记录并计数，不为它引入复杂 keyed 结构（eino 侧若有 per-call option 透传再升级）。
- **版本兼容窗口**：P1 出参新增字段后、P2 守卫上线前的混合版本里，守卫对「无身份字段的结果」判 unknown 不拦截——灰度顺序必须 P1 先行（agentkit 先发，bianque 后升）。
- **use_skill 之外的 MCP 工具无内容契约**：M2 类违规在这些工具上不可检（§2 非目标）；OTel span 的 declared/actual 并排留痕保底人工审计。
- **agentkit 本地 replace 工作流**：P0/P1 改动在 `~/my_project/lacus/agentkit`，实弹回归通过后推送打标，bianque 消费侧同步升 require（照 v0.9.6/v0.9.7 节奏）。

## 14. 实施偏差记录（2026-09-15 实施完成后回填）

实施按本 spec 完成并全绿（bianque 单测 + e2e；agentkit v0.10.3 已推送打标）。以下为实施期依据代码实况做出的偏差，均已回写测试钉死：

1. **InvalidateAliases 砍除（§6 顺带项）**：bianque 消费的是 `skill.Library`（内存多根库，`CanonicalName` 每次 byName/Title 线性扫描、零缓存），且 reload 走「新建 Library 整体替换」——stale alias 对该 Provider 不成立。FileProvider 的 aliases 缓存问题保留为 agentkit 侧已知边界，本批不动。
2. **s.Name 一致性断言砍除（§6）**：Provider 契约中 `Skill.Name` 语义不一致——FileProvider 返回 frontmatter 展示名、Library 返回规范引用名，断言 `s.Name == canonical` 会误伤 FileProvider。自证字段由守卫侧对照库真值校验，源头断言无增益。
3. **watchdog INV3 砍除（§8）**：tool_result 事件载荷截断至 2000 字符，事件面无法重算 checksum——内容级校验由 IdentityGuard 在执行边界全量覆盖（可见完整输出），watchdog 保留 INV1（declared_not_executed）/INV2（unpaired_result）。
4. **checksum 口径修正（Global 约束）**：spec §1 写「sha256[:8]」与 §6「sha256 前 8 字节」歧义——实现为 sha256 全量 hex 的前 16 字符（= 前 8 字节），FileProvider 与 Library 两 Provider 口径一致，测试钉死 `len==16`。
5. **span 层级简化（§8）**：iteration 以 `bq.iteration` 属性承载不开子 span；session span 简化为全 span 携带 `bq.session_id/bq.case_id/bq.step_id` 属性（trace 以 step 为根）——会话入口路径多（创建/恢复/接管/自动化），根 span 改造留待观测面二期统一。
6. **e2e 覆盖形态（§11 E-1~E-7）**：mock LLM 无 tool_calls 能力，E-1/E-2/E-3 的链路语义由 Go 集成测试覆盖（runner identity_test 判别语义 8 态 + scheduler scheduler_identity_test 接线/中断收敛，race 下全绿）；e2e 面以全量回归保线缆零破坏。
7. **Notify 复用既有 Notifier（§9/P4）**：实施时发现 `service.Notifier`（WP-N1）已具备 wecom/dingtalk/feishu/raw 四通道封装，新事件走 `IdentityViolationAlert` 方法 + main 侧 `identity-watch` bus 订阅者，未新建 notify 包。
8. **违规动作词表**：事件 payload 的 `action` 字段一期未注入（fail_call/abort_step 区分可由 violation 类别 + 会话是否中断推导），前端卡片文案按类别渲染；二期若动作可配再显式透传。
