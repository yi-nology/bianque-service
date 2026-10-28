# 上游下沉建议：运维工作台这轮攒的能力，哪些该进 agent-harness / agent-memory

> 批次四百五十五（控制台运维工作台，2026-10-28）。对照仓：
> `agent-harness`（本地副本）、`agent-memory`（本地副本）、`oagentkit/mcpkit`（v0.8.6 +
> upstream main）、`oekit/logx`。
>
> **判据框架沿用** `docs/HARNESS_MEMORY_COMPOSITION_20261020.md` 已立的边界：
>
> > **harness 管「这一轮里，谁跑、什么顺序、工具怎么过门、崩了怎么续」**
> > **memory 管「这一轮之外，还知道些什么」**
>
> 本文只写**实测到的形状**，每条给出代码位置；判断部分标明是「裁定」还是「事实」。

---

## 一、结论速览

| # | 能力 | 该去哪儿 | 强度 |
|---|---|---|---|
| 1 | 执行轨迹投影器（事件流 → 一轮 turn 的步骤序列） | **agent-harness**（新 `trajectory` 包） | 强 |
| 2 | 一次性短时授权票据原语 | **agent-harness**（新 `ticket` 包） | 强 |
| 3 | 工具副作用留痕口（文件改写留痕的通用契约） | **agent-harness**（`contract` 增一个可选出口） | 中 |
| 4 | 交互式远端会话接口（PTY + shell + resize） | **agent-harness**（先接口后实现） | 中（抽取成本高） |
| 5 | 轨迹事件作为 raw event 的一类 | **agent-memory**（**条件式**） | 弱—条件式 |
| 6 | 改前内容的存储形态 / 前端工作台 / SSH 凭据面 | **不下沉**（宿主私有） | — |

⭐ **额外发现**：harness 的 `contract.ToolBinder` 注释固化了 mcpkit 那个危险缺省
（`allow 为空 = 取该 server 全部工具`）——即本轮给 mcpkit 提的 issue #28 的同款
语义。详见 §五。

---

## 二、该下沉到 agent-harness 的四项

### 2.1 ⭐ 执行轨迹投影器（最强候选）

**事实**：harness 的事件面**已经拥有全部语义原语**，只缺「投影」这一步。

| 语义 | harness 已有 | 位置 |
|---|---|---|
| 工具调用与**配对** | `EventToolCall` / `EventToolResult` | `eventbus/eventbus.go:68-69` |
| 配对不变量（被动 watcher） | `EventToolPairingLeak`（reason=`declared_not_executed\|duplicate_result`） | `eventbus/eventbus.go:228` + `watchdog/watchdog.go:124` |
| 环节生命周期 | `EventStepStarted` / `EventStepFinished` | `eventbus/eventbus.go:30-31` |
| 轮次生命周期 | `EventTurnStarted` / `EventTurnEnded` | `eventbus/eventbus.go:53-54` |
| 事件词表规模 | 93 个类型 | `eventbus/eventbus.go` |

**缺口**：**没有「把事件流投影成一轮 turn 的步骤序列（含实测耗时、配对、摘要）」的通用件**。
于是每个宿主自己写：Octop 写了一份（Python `trajectory/projector.py`），扁鹊写了
一份（TS `components/workbench/trajectory/trajectoryModel.ts`）——**两份已经漂移**：

- Octop 的 `duration` 模式**时长是按 payload 体积估算的**（assistant = `120 + size*2` ms）
  ⇒ 不是测量；
- 扁鹊改成了**真时间轴**（`occurred_at` 实测时刻 + `latency_ms` 实测耗时），并且
  **无实测耗时就不画宽度**。

而 Octop 的 utils 里其实已经有能显示真实并发的 `"actual"` 模式，**但它的 Drawer
从不暴露**（`mode = durationOn ? "duration" : "sequence"`）——典型的「口径没单源
就长不出能力」。

**裁定**：投影器归 harness。理由：它离事件源最近（拥有词表 + 配对语义 + watchdog），
且「这一轮里的步骤序列」正是 harness 的领域（**这一轮里**）。抽什么：

- `trajectory` 包（Go）：输入事件流 → 轨迹行（kind / 起止 / 实测耗时 / 配对 / 摘要）；
- **前端渲染不下沉**（各宿主技术栈不同；扁鹊的 TS 投影可以留着，或改为消费
  harness 输出的轨迹事件）。

**收益**：口径单源后，「并发工具调用能不能看出并行」这类问题一次解决——它是
配对 + 时间戳的函数，只有在拥有配对语义的那一侧才能算对。

### 2.2 一次性短时授权票据原语

**事实**：harness **没有任何票据原语**（grep `nonce|single.use|one-time` 只命中
vendored 缓存目录）。

**这轮在扁鹊做出来的**（`internal/terminal` 的 ticketStore）：随机 id + **单次消费**
（用过即焚）+ TTL + 用途绑定（票据里带目标，会话 id 从服务端解析）。

**通用性**：任何宿主要把控制台 / IM / 长连接暴露出去都要它。Octop 的做法是
**把长期 JWT 塞进 query**——那是缺陷（落访问日志与代理日志）；扁鹊本轮改成票据。

**裁定**：下沉一个 `ticket` 包（签发 / 消费 / TTL / 用途绑定）。**策略留宿主**
（谁能签、签给谁、授权什么范围）——harness 只提供机制面，与
`HARNESS_MEMORY_COMPOSITION` 的「harness 不得长出领域知识」边界一致。

### 2.3 工具副作用留痕口

**事实**：`contract` 包的 `StepSink` 覆盖的是**编排推进**（环节建行 / 收口），
**不覆盖「工具对外部系统做了什么」**。

这轮做的是其中一个形态：**文件改写前留痕改前内容**（`tools/workspacearchive`）。
别的形态（改配置、删资源、动数据库）同构。

**裁定**：在 `contract` 增一个**可选的**副作用留痕出口（缺省 no-op，宿主自选实现），
**存储与展示留宿主**（审计/治理面）。

⚠️ **不要塞进 `offload`**：offload 是**输入侧上下文计量**（内容寻址 + 占位文本 +
模型可取回 + 两阶段首次不替换）；而改前内容归档是**副作用留痕**——**模型根本不需要
旧内容**（它要的是「写成功」），因此：无占位文本、无取回往返、非内容寻址、
按「会话 + 时间」组织（同一内容被改两次是两个事件，不是同一份）。形态不同，
混在一起会污染 offload 的模型。

### 2.4 交互式远端会话接口（先接口后实现）

**事实**：这轮在 `tools/sshx` 加了 `Conn.NewShell`（开 PTY + 起 shell + 改窗口大小，
等价 `ssh -t host`）。这是**任何运维型 agent 宿主都要的能力**（agent 要能接管目标机；
Octop 也有同款）。

**为什么不能直接抽**：sshx 依赖扁鹊的**凭证面**（`BQ_SSH_CONFIG_DIR` 目录 + 凭证
staging 注入）——那是平台私有的，agent-harness 抽不出干净边界。

**裁定**：harness 先定接口（如 `exec.Session`：Read / Write / Resize / Close），
**实现留宿主**（扁鹊的 sshx 实现、别的宿主自己的）。这与 harness 既有的
`ToolBinder` 思路一致：**编排侧只说「我要什么」，不关心它从哪来**。

---

## 三、该下沉到 agent-memory 的：只有一项，且是**条件式**

### 3.1 轨迹事件作为 raw event 的一类（条件式）

**契合点**：agent-memory 的 `types/raw.go` 已有：
- `EventToolResult`（工具产出，标注为「**高危来源**」，落库前脱敏面主要针对它）；
- `OriginKind`（tool / user / model / external / operator，**结构化**来源声明）；
- `Provenance`（来源凭证，「记忆一旦跨会话持久化并可导出，来源就成了**治理判据**」）。

⇒ 若某宿主要「**跨会话**回忆某次诊断的执行过程」，这些原语现成可用。

**但（裁定）**：agent-memory 的定位是「**跨会话的长期记忆内核**…**不认识任何宿主
领域概念**」。**执行轨迹是「这一轮里」的流水，不是「这一轮之外」的记忆** ⇒
默认**不接**。

⚠️ **明确不能下沉**：扁鹊的 `bq_event` **同时是审计面**（append-only 审计表，
「SSE 与审计的共同事件源，禁止 UPDATE」）⇒ **审计事件存储不进 agent-memory**
——留存期 / 导出 / 治理是平台责任，agent-memory 是「可迁移记忆」，两者边界不同。

---

## 四、明确**不该**下沉的

| 能力 | 理由 |
|---|---|
| 改前内容的**存储形态**（会话目录 + sidecar meta + 条数护栏） | 审计与治理面，宿主私有；harness 只出契约（§2.3） |
| 前端工作台 / 停靠面板 / 轨迹渲染 / 行级 diff | 宿主私有（技术栈与产品形态不同）；**harness 不得长出领域知识** |
| SSH 凭据面（ssh_config 目录 + staging 注入） | 平台私有（凭证平面），与 `approvaltoken` 同款定位 |
| 终端**票据策略**（谁能签、admin 专属、缺省硬关） | 宿主治理决策，机制面才下沉（§2.2） |

---

## 五、⭐ 意外发现：harness 契约面与 mcpkit 的两处语义缺口**对上了**

这轮给 `oagentkit/mcpkit` 提的 issue #28 / #30，与 agent-harness 的 `contract`
注释**逐字对应**：

```go
// contract/contract.go:94-99
type ToolBinder interface {
    // Tools 按 server + allow 白名单取工具面。
    // allow 为空 = 取该 server 全部工具。        ← 与 mcpkit issue #28 同款
    // 该 server 级失败（未装配/未返回）必须显式报错，不得静默返回空面——
    // 空面会让编排把「没工具」误判成「工具失败」，两者处置完全不同。
    Tools(ctx context.Context, server string, allow []string) (Tools, error)
}
```

- **#28**（`Allow` 空 = 全量授予，含破坏性工具）：**harness 契约面把这个危险缺省
  写进了「换宿主不必改编排逻辑」的核心接缝** ⇒ 每个实现该契约的宿主都会继承
  「空 = 全量授予破坏性工具」。**正解路径**：先在 harness 契约面把语义改掉
  （契约是上游权威口径），再让 mcpkit 实现面跟上；单改 mcpkit 会让契约与实现
  再次分家。
- **#30**（取指定工具只能靠 `res.Tools[0]` 位置假设）：**契约面已经写下了正确
  判据**（「必须显式报错，不得静默返回空面」），**缺的是 mcpkit 的实现能力**
  ⇒ 正解是 mcpkit 加 `Pool.Tool(ctx, spec)`，让实现面能兑现契约面已有的要求。

⇒ **这改变了 issue #28/#30 的处置顺序**：不是「等 mcpkit 有人接」，而是
**mcpkit 实现面先改（已改，见下）→ 下游扁鹊配套适配**。

#### ⭐ 修正（2026-10-28 实跑后）：harness 契约面**不必**改口径

初版本文写的是「harness 契约面先改口径」，实跑 mcpkit v0.9.0 + 适配扁鹊后
**判定该结论过于武断**。理由：两处的「allow 空」**不在同一层**：

| | 语义层 | 「空」的含义 | 该不该一致 |
|---|---|---|---|
| `contract.ToolBinder.Tools(ctx, server, allow)` | **编排意图面**（我要这个 server 的这些工具） | 全部工具 | — |
| `mcpkit.ToolSpec.Allow` | **装配缺省面**（这个 server 的目录里哪些要装配出来） | v0.9.0 起=不授予任何 | — |

⇒ 契约面说的「空 = 全部工具」是**编排意图**，由实现方负责翻译成装配语义
（`AllowAll: true`）——**这正是 `ToolBinder` 抽象的用意**（「编排侧只说我要什么，
不关心工具从哪来」）。⇒ **契约面不改**（改了就反而把「意图面」与「装配面」焊死）。

⭐ 但**风险仍真实存在**，只是落点不同：危险不在契约，而在**配置层**——
「`allow: []` 看起来像没限制，实际是全给破坏性工具」这件事**在配置里不可见**。
⇒ 真正的收敛是**把 pack 里的「全给」写成显式白名单**（内容单源在 hub 仓），
而 mcpkit v0.9.0 的缺省拒绝正是**逼出这件事**的机制（不改配置就会被拒 ⇒ 可见）。

---

## 六、建议的落地顺序

| 序 | 动作 | 仓 | 依赖 |
|---|---|---|---|
| 1 | ~~契约面改 `allow` 空值语义~~ ⇒ **已撤销**（两处不在同一层，见 §五修正） | agent-harness | — |
| 2 | mcpkit 实现面：`Allow` 空=不授予（#31）+ 工具名带命名空间（#32）+ `Pool.Tool`（#33） | oagentkit/mcpkit | ✅ 已完成 v0.9.0 |
| 2b | **扁鹊配套适配**（把编排意图面翻译成装配面 + 工具名判据兼容） | bianque | ✅ 已完成 |
| 3 | harness 新增 `trajectory` 包（事件流 → 轨迹行）+ `ticket` 包 | agent-harness | — |
| 4 | 扁鹊消费：轨迹投影改吃 harness 输出；票据换用 harness 原语；回收本地兜底 | bianque | 2,3 |
| 5 | harness `contract` 增副作用留痕口 + `exec.Session` 接口 | agent-harness | — |
| 6 | logx 补 `Nop()` / 关闭档（issue #41） | oekit/logx | — |

⭐ 纪律（沿用本仓既有）：**上游修好了，自己那份兜底就得撤**——第 4 步的「回收
兜底」不是可选项，留着就是双源漂移。
