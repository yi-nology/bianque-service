# 控制台「会话页」深度重构设计（批次五百一十）

- 日期：2026-11-07
- 状态：待审
- 范围：`web/src` 会话页全部 + 事件契约（`idl/`）+ 会话快照端点（`biz/handler/bianque`）

## 0. 用户裁定（2026-11-07）

1. 允许**破坏性**前后端一起重构；
2. 历史库可以清空，**不做老事件兼容**；
3. 选方案 C（整页重构），分四阶段落地；
4. 契约 = 每类 payload struct + 生成 `EventType` 联合；快照 = 聚合态 + 事件流；运行面板 = 右侧常驻可折叠。

## 1. 现状（可验证事实）

### 1.1 同一事件流被 5 套渲染器各自派生

| 渲染面 | 文件 | 行数 |
|---|---|---|
| 对话时间线 | `components/timeline/EventTimeline.tsx` | 641 |
| 观测流 | `components/timeline/ObservationFeed.tsx` | 529 |
| 观测台（脑图/瀑布/回放） | `components/session/BrainView.tsx` | 1392 |
| 轨迹账本（工作台抽屉） | `components/workbench/trajectory/*` | 4 文件 |
| 思维流 | `components/timeline/ThoughtStream.tsx` | 198 |

派生逻辑散在 `utils/{timeline,rounds,thoughtStream,execTimeline,waterfall,brain,stepTree,planReport}.ts`。
同一个概念（轮次 / 环节 / 工具调用对）有 3–5 份实现。

### 1.2 契约面无类型

- 前端：`WireEvent.payload: Record<string, unknown>`（`types/domain.ts:83`）。
- IDL：`idl/session.thrift` 只有视图结构，**没有事件 schema**。
- 上游：`github.com/yi-nology/agent-harness/eventbus.Event.Payload` 是 `map[string]any`，事件类型常量也在上游包内（外部仓，不可改结构）。

后果：每个 consumer 自己 `payload.xxx as any` 摸字段；字段改名/缺省无任何机械拦截。

### 1.3 数据链路现状

- 前端回填：`hooks/useSessionEvents.ts` 的 `backfillEvents` —— REST 分页 **≤10×500=5000 条**，再开 SSE `after=cursor`。
- 事件窗：`store/sessionStore.ts:20` `MAX_EVENTS = 1000` ⇒ 回填量与窗口错位，靠"锚点豁免"裁剪切保住重点。
- 服务端回放：`bianque_api.go` 分页循环 **200×500=10 万条**，仅 `after=0`（游标归零，如重新登录）时触发。
- 审批：只有 `approval_requested` 事件到达后才二次拉取（`sessionStore.ts:413`）；事件窗裁剪后历史审批卡不可恢复。
- 终报：`getSession` 之后**单独**再拉一次 case report（`fetchReport`）。

### 1.4 页面壳与巨石组件

- `App.tsx` 内联 Welcome / skeleton / WorkbenchDock 装配。
- `SessionHeader` 639 行、`Composer` 591 行。
- `BrainView` 一个文件里同时有 SVG 几何、回放引擎、基线 API、瀑布图。

## 2. 目标与非目标

### 目标

- **G1 契约类型化**：IDL 定义每类 payload，Go 常量单源定义词汇表；Go 侧唯一构造器；TS 侧判别联合 + 编译期穷尽。
- **G2 数据链路**：聚合态快照 + 增量事件流；首屏不再回填数千事件；审批/终报进快照。
- **G3 投影单源**：一份 runtime 模型喂所有视图，删除重复派生。
- **G4 组件边界**：单文件 ≤300 行。
- **G5 信息架构**：对话流 + 右侧运行面板（轨迹/观测/脑图/瀑布 四个投影）。
- **G6 新能力**：跨会话对比、会话内事件检索、断点回看。

### 非目标

- 不改引擎侧事件的**产生时机**与业务语义（只改载荷类型与消费面）。
- 不改审批 / 执行 / 报告的业务规则。
- 不做多副本架构改动（SSE 仍单副本直投 + PG 尾随兜底）。
- 不引入新的状态库（仍 zustand）。
- 不为老事件做兼容层（用户裁定：库可清）。

## 3. 架构

### 3.1 前端分层

```
web/src/
  types/
    api/sessions.ts     生成（ts-gen）：每类 payload 接口 Ev*（登记在 idl/session.thrift）
    eventkinds.ts       生成（event-gen）：EventKind 联合 + EVENT_KINDS（**不落 api/**）
    events.ts           手写：EventPayloads + TypedKind（P1 按批增长，全量映射留 P3）
  runtime/
    normalize.ts        WireEvent → DomainEvent（唯一解析点）
    reducer.ts          (RuntimeState, DomainEvent) → RuntimeState（增量）
    projections/
      conversation.ts   对话流条目
      steps.ts          环节树
      trajectory.ts     轨迹账本（吸收 workbench/trajectory + execTimeline）
      metrics.ts        token / 时延 / 用量
      brain.ts          脑区活动 + 病灶链（吸收 utils/brain 纯计算）
  views/
    conversation/       纯渲染（现有 timeline/* 迁入）
    runtime-panel/      面板壳 + 四个投影 Tab
    composer/ header/
  session/              SessionShell（装配、滚动、快捷键、响应式）
```

**依赖方向**：`views` 只依赖 `runtime` 的类型与 `types/events`；`runtime` 只依赖 `types`；禁止 `views` 直接 import 旧的 `utils/(timeline|rounds|thoughtStream|execTimeline|waterfall|brain|stepTree)`（迁移完成后加 grep 门禁）。

### 3.2 后端分层

```
idl/session.thrift               事件契约（每类 payload struct；一期落点见 4.1）
internal/engine/events/          事件词汇表（kinds.go）+ 每类事件的唯一构造器
internal/tooling/eventgen/       Go 常量 → web/src/types/eventkinds.ts（EventKind 联合）
biz/handler/bianque/…            /snapshot 端点
```

## 4. 事件契约

### 4.1 IDL 形态

> **落点修正（2026-11-08，写实施计划时核实）**：`make idl-gen` 只跑
> `hz update --idl idl/bianque.thrift`，新开 `idl/event.thrift` **不会**产生 Go 结构体；
> 而 `bianque.thrift` 已 `include "session.thrift"`。因此一期把事件载荷结构登记在
> `idl/session.thrift`（零新增装配，Go 落 `biz/model/session`、TS 落 `types/api/sessions.ts`）。
> 载荷类型超过单文件可读规模时，再拆 `idl/event.thrift` 并由 `session.thrift` include
> （届时须验证 hz 对传递 include 的生成行为）。

```thrift
struct ReasoningPayload { 1: string text  2: i32 iteration }
struct ToolCallPayload  { 1: string tool  2: string args  3: i32 iteration
                          4: optional string call_id  5: optional string program }

struct EventEnvelope {
  1: i64 id
  2: string session_id
  3: optional string case_id
  4: optional i64 step_id
  5: string type            // 判别键（取值 = EventType 联合，见 4.2）
  6: string level
  7: string occurred_at
  8: i32 v                   // schema 版本，首版 = 1
}
```

判别键沿用 `type`（上游 eventbus JSON 已是 `type`），避免为改名而改 40 个消费点。

**为什么不用 thrift enum**：thrift enum 是 int 语义，而 `tscodegen` 把 `Category_Enum` 映射成 `number`
（`internal/tscodegen/tscodegen.go:238`）——把它当判别键会得到一个数值型 type，与 wire 的字符串不符。
词汇表因此单源在 **Go 常量**，见 4.2。

### 4.2 生成物与穷尽性

> **落点修正之二（2026-11-08，写实施计划时核实）**：
> ① 载荷 struct 落 `idl/session.thrift`（见 4.1），故 `make ts-gen` 产出的是
> `web/src/types/api/sessions.ts` 里的 `Ev*` 接口，**不需要**在 `DomainOf` 新登记域。
> ② 生成器落 `internal/tooling/eventgen`（`go run ./cmd/tool event-gen`）——`cmd/` 已于
> 批次三百五十六收拢成族门面，新平铺 `package main` 违背该收拢。
> ③ 生成物落 `web/src/types/eventkinds.ts`，**不进 `types/api/`**：`tscodegen.Check` 会把
> 该目录下非 ts-gen 产物判成「IDL 之外的手写件」并让 `go test` 变红。
> ④ 词表规模 = **85**（上游 `eventbus.Event*` 常量并集），不是既有 `EVENT_TYPES` 的 40
> ——那 40 条是一份独立手写词表，P1 不动它（P3 删）。

- `make idl-gen` → Go payload struct（登记在 `idl/session.thrift`）。
- `make ts-gen` → `web/src/types/api/sessions.ts` 的 `Ev*` payload 接口。
- **词汇表单源**：`internal/engine/events/kinds.go`（值直接引用上游常量，不复制字面量）+ `All()`。
- **新增 `make event-gen`**（`internal/tooling/eventgen`）：读 `All()` → `web/src/types/eventkinds.ts` 的
  `EVENT_KINDS` 数组与 `export type EventKind = (typeof EVENT_KINDS)[number]`。
  **与 ts-gen 分文件产出**（两个生成器写同一文件必然互相覆盖）；两份产物都入库，漂移检查同 ts-gen
  （挂在 `go test` 上，不另设 Makefile 检查目标）。
- `types/events.ts`（手写、非生成物）——**按批增长，不做一次性全量映射**：
  ```ts
  export interface EventPayloads { reasoning: EvReasoning; /* … 当前批次已迁的 kind */ }
  export type TypedKind = keyof EventPayloads;
  export const TYPED_KINDS: readonly TypedKind[] = [/* … */];
  ```
  P1 只迁 7 类（`reasoning`/`text`/`reasoning_delta`/`text_delta`/`tool_call`/`tool_result`/`step_finished`）。
  **为什么 P1 不写 `{ [K in EventKind]: Payload }`**：那会逼人立刻写 78 个 interface，
  产物是 78 份「看起来 typed 其实全是 `as`」的壳，比 `Record<string, unknown>` 更骗人。
  全量 mapped type 是 **P3 的收敛条件**（届时 `TypedKind` 必须等于 `EventKind`）。
- 契约测试：
  - Go 侧：`All()` 无重复 / 返回副本 / **仓内引用到但未登记的事件常量即红**（值从上游源码 AST 取）；
  - 逐类：构造器键面 ≡ IDL struct 键面（JSON 往返比对，可选键缺席合法）；
  - 前端：`TYPED_KINDS` ⊆ `EVENT_KINDS`（集合比对）+ 数量 ratchet（涨一批改一次数字）。

### 4.3 生产者归口

- 载荷只能由 `internal/engine/events` 的构造器产出，构造器内部把类型化 struct 转成 `map[string]any`（上游 `Event.Payload` 类型不可改）。
- 门禁 **`make event-check`**（`internal/tooling/eventcheck`，进 `ci-verify`）：用 `go/parser` 判
  `Pub/Publish/PublishEvent` 实参里的 `map[string]any` 字面量，以及 `eventbus.Event{Payload: …}`——
  只准出现在 `internal/engine/events`。
  **不写成 archcheck `forbid_regex`**：载荷字面量跨多行、含引号与花括号，正则判据会变成
  永不命中的假门禁（本仓实弹）。豁免登记 `docs/EVENT_PAYLOAD_ALLOWLIST.txt`，粒度是
  **文件 + 计数 + 理由**：计数变大=新增债务、变小=豁免过期，两者都红。
- 迁移分批：P1 迁 7 类（思考/答复/分片/工具调用/工具返回/环节收口）；P2 随 reducer 迁
  对话与用量面；P3 迁链/图/决策/告警并收掉全部豁免（届时 allowlist 清空）。

### 4.4 未知类型与版本

`v` 首版 1。前端遇到**未知 v 或未知 type** 的帧：保留原始帧进 `unknown` 桶，运行面板可查看、不丢不猜（与既有 `eventsDropped` 的诚实性纪律同源）。

## 5. 数据链路

### 5.1 快照端点

`GET /api/v1/sessions/:id/snapshot` → `SessionSnapshotView`：

| 字段 | 说明 |
|---|---|
| `session` | `SessionView`，含 goal / conv_mode / pending / memory / 用量汇总 |
| `steps` | `list<StepView>` |
| `approvals` | 会话内全部审批（**不再依赖事件回放**） |
| `last_event_id` | 增量游标 |
| `report_md` | 终报 Markdown（等价现在单独拉的那份；无则空） |

替代：`getSession` + 审批二次拉取 + 报告单独拉取 = **一次请求**。

### 5.2 SSE 语义

- 客户端先 snapshot 取 `last_event_id`，再 `GET …/events?after=last_event_id`。
- 保留 `after=0` 全量回放作兜底，但客户端不再主动使用。
- `format=json&before=` 保留给"加载更早"（滚动到顶按需拉）。
- 心跳 / 指数退避重连 / 401 等待重登逻辑不变（`useSessionEvents` 既有行为保留，只改起点）。
- 快照与订阅之间的空档：沿用现有"先订阅再回放"手法——先建订阅拿实时缓冲，再查快照，然后按 `last_event_id` 去重合并。

### 5.3 store 形态

```ts
interface SessionState {
  snapshot: { session; steps; approvals; report } | null;
  runtime: RuntimeState;        // reducer 产出
  cursor: number;
  window: { earliest: number; latest: number; dropped: number };
  unknown: WireEvent[];         // 未识别类型/版本
}
```

- `applyEvent`：normalize → reducer 增量 → 入窗。
- `MAX_EVENTS`：1000 → 3000，超出仍按锚点优先裁剪。
- 首屏：snapshot + 尾部窗口（≤500 事件），不再 5000 条回填。

## 6. 运行时模型

```ts
interface RuntimeState {
  conversation: ConversationItem[];   // 对话流条目
  steps: StepNode[];                  // 环节树
  trajectory: TrailRow[];             // 轨迹账本
  metrics: MetricsSnapshot;           // token / 时延 / 用量
  brain: BrainModel;                  // 脑区活动 / 病灶链 / 分布
}
```

- 所有派生只在这里发生；视图组件**只读**。
- 每个投影 = 纯函数 `(prev, event) => next`，保留结构共享，避免整表重建。
- 现有 `utils/*` 的纯计算迁入 `runtime/projections/*`；迁移期原文件降为 re-export 薄壳，P3 末删除。
- 门禁（P3 验收）：`views/` 下 grep 不到旧派生模块的 import。

## 7. 组件拆分

| 现状 | 拆为 | 目标行数 |
|---|---|---|
| BrainView 1392 | `runtime-panel/brain/{BrainCanvas, RegionDetailCard, PathwayLayer, PlaybackBar, WaterfallStrip, MetricsBar, useBrainModel, usePlayback}` | 每 ≤200 |
| EventTimeline 641 | `conversation/{Stream, Toolbar, FindBar, ApprovalFocus, useAutoScrollOnNew}` | 每 ≤250 |
| ObservationFeed 529 | `runtime-panel/observation/{List, ObsBubble, RoundFeed, ToolRow}` | 每 ≤200 |
| SessionHeader 639 | `header/{MetaBar, TokenBar, CapabilityTags, SessionActions, InstructionModal}` | 每 ≤200 |
| Composer 591 | `composer/{Shell, SlashMenu, ModePicker, QueueBar, draft}` | 每 ≤200 |

规则：
- 容器（store 订阅）与展示（纯 props）分离；展示组件可单测。
- 只传渲染所需的最小 props，不传整个 store。
- 单文件 ≤300 行（先告警，P3 末转阻断）。

## 8. 信息架构

```
SessionShell
├── SessionHeader（元信息 / 能力标签 / 操作）
├── 主体
│   ├── ConversationStream（主视图）
│   └── RuntimePanel（右侧常驻，可折叠 / 拖宽）
│       ├── 轨迹 Tab（账本 + 指标条）
│       ├── 观测 Tab（轮次 / 工具 / 思考）
│       ├── 脑图 Tab（脑区 + 病灶链 + 回放）
│       └── 瀑布 Tab（环节时间线）
└── Composer
```

- 小屏（<900px）：运行面板收为底部抽屉（复用 `WorkbenchDock` 浮窗形态）。
- 删除入口：Header 的脑图按钮、工作台轨迹抽屉、时间线的"思维流"视图切换——三者并入面板对应 Tab。
- 保留：时间线的流式 / 树形切换（它们都是对话流的投影），查找栏，审批定位锚点（`data-jump`）。

## 9. 测试策略

| 层 | 手段 |
|---|---|
| 契约 | Go 三向集合测试；TS `Record` 编译期穷尽；`make ts-gen` 漂移门禁（既有） |
| 投影 | 每个投影一组表驱动用例：事件序列 → 期望投影；覆盖裁剪、未知类型、乱序、重复 id |
| 组件 | vitest + RTL；关键展示组件的结构断言 |
| 视觉 | 运行面板展开/折叠、小屏抽屉的截图对比（e2e 附件） |
| e2e | 既有会话面断言全绿；新增"快照 + 增量"路径断言（首屏事件数、审批卡不依赖回放） |
| 变异 | 每阶段 ≥2 个"坏实现必红"：reducer 漏 kind ⇒ 投影用例红；archcheck 规则放宽 ⇒ 门禁红 |

## 10. 阶段与验收

### P1 契约类型化（可独立合并）

- 交付：`idl/event.thrift`、`internal/engine/events/kinds.go`、`cmd/bq-eventgen` + `make event-gen`、
  `internal/engine/events` 构造器（前 20 类）、archcheck `eventbus-payload-literal` 规则、
  `types/api/events.ts` 与 `types/api/eventkinds.ts`（生成）、`types/events.ts`（手写映射）、`runtime/normalize.ts`。
- 验收：三向集合相等；payload 字面量归零（grep + 门禁）；`make architecture-check` 过；全量 `go test` 绿；前端类型全绿且既有测试不退化。

### P2 快照 + reducer

- 交付：`/snapshot` 端点 + `SessionSnapshotView`（IDL）、store 重写、SSE 起点改造。
- 验收：首屏网络事件 ≤ 500 + 快照；重新登录不再触发全量回放；**无任何事件回放时审批卡仍可见**；>5000 事件长会话打开耗时前后对比留档。

### P3 组件 + IA

- 交付：拆分表全部落地；运行面板；删除重复入口。
- 验收：单文件 ≤300 行；`views/` 不 import 旧派生模块；视觉截图对比；e2e 全绿。

### P4 新能力

- 跨会话对比：复用 `api/brain.ts` 的 `compareSessions` / 基线样本。
- 会话内检索：`useSessionFind` 升级为 kind / 时间 / 角色多维过滤 + 跳转。
- 断点回看：把 BrainView 的回放引擎泛化到对话流（播放头 + 事件锚点）。

## 11. 风险与处置

| 风险 | 处置 |
|---|---|
| 40 类事件 IDL 化工作量 | 分两批；未迁移类型在 P1 走 `unknown` 兜底，不阻塞 |
| 上游 eventbus 常量与 IDL 漂移 | 三向集合测试，任一侧漂移即红 |
| SSE 语义变化影响 e2e / 外部嵌入（extapi） | 保留 `after=0` 兜底与 `before` 分页；extapi 桥接面回归 |
| 并行会话共用工作树 | `git add` 显式列路径；提交后 `git show --stat` 核对；批次号先核占用 |
| 视觉回归 | 截图对比；**不做双路径开关**（破坏性重构不分叉，避免两套并存） |

## 12. 批次与提交纪律

- 批次号：**五百一十**（提交前 `grep '^| 五百一十' BATCHES.md` 复核占用）。
- 提交：`git add <明确路径>`，禁用 `git add -A`。
- 门禁：`make architecture-check`、`make web-test`、`make console-build` 与 `CGO_ENABLED=0 go build ./...` **成对**、`make ci-verify`。
