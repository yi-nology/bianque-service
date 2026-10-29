# 控制台运维工作台设计（停靠面板 + 运行轨迹 + 页面终端 + 工作区 + 改动 diff）

> 批次：四百五十五。台账：`docs/PRODUCT_EVOLUTION_20261020.md` §8.97。
>
> ⚠️ 批次号说明：**四百五十四已被台账 §8.96 占用**（2026-10-27「外部接入面在
> 215 上生产」批次，其 BATCHES.md 条目尚未落库）⇒ 本批取 **四百五十五**，
> 避免与并发批次撞号。
> 对标来源：`github.com/TencentCloud/Octop`（MIT）控制台 `dashboard/` 的
> `pages/Control/Terminal/`、`pages/Chat/components/Trajectory*`、
> `pages/Agent/Workspace/`、`pages/Chat/components/ChatDock*` 四组实现。
> Octop 源码已落盘 `/Users/zhangyi/my_project/Octop`（对照用，非依赖）。
>
> **本文档是实现契约，不是愿望清单**：每个阶段都标注了「改哪些文件、
> 走哪些门禁、验收判据是什么」，阶段未达成判据即不得进入下一阶段。

---

## 1. 背景：为什么是「工作台」而不是「四个新页面」

Octop 把终端 / 轨迹 / 工作区 / 文件改动做成**同一个停靠面板体系的不同 tab**，
而不是四个独立页面。原因是这四件事共享同一个上下文——**当前会话**：
终端连的是这个会话正在诊断的主机，轨迹是这个会话的执行流水，工作区是
这个会话看得见的文件，改动是这个会话造成的。

扁鹊是远程诊断平台，专家跑在目标主机上。照搬 Octop 的**形态**（停靠面板），
但把**落点**从「本机」改到「会话上下文」：

| Octop | 扁鹊对应 | 落点差异 |
|---|---|---|
| 页面终端（本机 PTY） | 终端面板 | ①本机 PTY（先做）②目标主机 SSH（后续） |
| 运行轨迹（`trajectory_events` 表） | 轨迹面板 | 复用已有 `bq_event` + SSE，**零新端点** |
| 工作区（本机目录树） | 工作区面板 | ①目标主机远端文件树 ②会话产物 artifact 区 |
| 修改文件（仅路径清单，**无 diff**） | 改动面板 | ①artifact 版本 diff ②目标机文件改动 diff |

**⭐ Octop 自身在「修改文件」这块是缺口**（全仓无 diff 库、无 `DiffEditor`，
「改了文件」只是路径清单）⇒ 扁鹊这块不能照抄，要自建。

**⭐ Octop 自身「工作区树不随 Agent 写文件自动刷新」**（全仓
`workspace_changed` 类推送信号 0 命中）⇒ 扁鹊做这块时**要补上失效信号**。

---

## 2. 分期与验收

| 阶段 | 内容 | 后端改动 | 验收判据 |
|---|---|---|---|
| 一 | 停靠面板骨架（宿主 + 空 tab 壳） | 无 | 面板可开关/拖拽/切模式；tab 切换不 remount |
| 二 | 运行轨迹（时间轴 + 账本 + 检视 + 指标） | 无（复用事件流） | 轨迹与对话流同源同游标；指标口径单源 |
| 三 | 页面终端·本机 PTY | 新模块 `internal/terminal` | PTY 出字正确；缺省硬关；审计留痕 |
| 四 | 页面终端·目标主机 SSH | 同上（复用 sshx 交互式 shell） | ✅ 已落地：SSH 交互式 shell（真协议测试）；目标地址服务端解析 |
| 五 | 工作区（远端树 + 产物区） | 新端点（走 terminalx） | ✅ 已落地：远端树懒加载 + 只读预览 + **失效信号**；产物区复用已有 artifact 端点 |
| 六 | 改动 diff（artifact 版本 + 目标机改动） | 目标机改动需留痕 | ✅ 已落地：产物版本 diff + 目标机改动 diff（改前内容由 terminalx 写前落盘归档，见 §8.2） |

**每阶段独立可交付**，前一阶段红则不回滚后一阶段。

---

## 3. 总体架构

```
┌─ 会话页（Chat）────────────────────────────────────────────┐
│  Header / EventTimeline（现有）          浮动按钮列（新增） │
│                                              │ 打开工作台    │
│  ┌── WorkbenchDock（新增，右侧/底部停靠）──────────────────┐ │
│  │ [轨迹] [终端] [工作区] [改动]        ← tab 栏 + 拖拽条 │ │
│  │ ┌───────────────────────────────────────────────────┐ │ │
│  │ │ 当前 tab 内容                                     │ │ │
│  │ └───────────────────────────────────────────────────┘ │ │
│  └──────────────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────────────────┘
```

### 3.1 前端文件布局

```
web/src/components/workbench/
├── WorkbenchDock.tsx              宿主：模式切换 / 拖拽 / tab 栏
├── WorkbenchDock.module.less
├── useWorkbenchDock.ts            tab 注册表 + 尺寸持久化
├── tabs/
│   ├── TrajectoryTab.tsx
│   ├── TerminalTab.tsx
│   ├── WorkspaceTab.tsx           远端树 / 产物区 子视图切换
│   └── ChangesTab.tsx
├── trajectory/
│   ├── trajectoryModel.ts         纯函数：事件→轨迹行 / 指标聚合
│   ├── TrajectoryTimeline.tsx     三泳道时间轴
│   ├── TrajectoryLedger.tsx       事件账本
│   ├── TrajectoryInspector.tsx    单事件检视
│   └── TrajectoryMetricsBar.tsx   指标条
├── terminal/
│   ├── TerminalView.tsx           xterm 渲染层（**不认传输层**）
│   └── useTerminalSession.ts      会话层（WS + 重连 + 退避）
├── workspace/
│   ├── RemoteFileTree.tsx         远端目录树（懒加载）
│   ├── ArtifactPanel.tsx          产物区
│   └── DiffView.tsx               统一 diff 渲染
└── types.ts                       工作台自己的类型（不碰 types/api 生成件）
```

**⚠️ 纪律**：
- `web/src/types/api/` 是 IDL 生成件，**禁手编**；工作台自有类型放
  `components/workbench/types.ts`。
- HTTP 只经 `web/src/api/` 客户端。**WebSocket 例外必须登记**
  （policy `web-fetch-client-only` 的 `scope_exclude` 加 WS 客户端文件，
  并写拆除条件）——**先改 policy 再写代码**。
- 单文件 ≤ 1200 行（policy `max_file_lines`）。
- 图标用**线性 SVG**、不用 emoji；品牌主色有彩度、语义色用固定色板。

### 3.2 后端新增模块

| 模块 id | roots | requires | 说明 |
|---|---|---|---|
| `terminal` | `internal/terminal` | `[model, repo, credentials, auth, accesslog, metrics, conf]` | PTY 生命周期 + WS 升级 + 审计 |

**为什么独立成模块而不放进 `service`**：`service` 是编排层（依赖极多），
而终端是**系统资源面**（PTY fd、WS 连接），且**缺省硬关**——独立模块让
「关掉它」这件事在装配面一眼可见，也让 policy 能对它单独设约束。

---

## 4. 阶段一：停靠面板骨架

### 4.1 行为契约

| 项 | 契约 |
|---|---|
| 打开/关闭 | 浮动按钮列点「工作台」；关闭时**保留 tab 元数据**（不 remount） |
| 位置 | `right`（默认，宽 ≥280，上限 `innerWidth*0.7`）/ `bottom`（高上限 `innerHeight*0.75`）；移动端强制 bottom |
| 拖拽 | **拖拽期直接改 DOM style，pointerup 才进 state**（否则每次 pointermove 重渲染整棵会话树与 iframe） |
| 持久化 | `localStorage`：尺寸、模式、打开的 tab 集合 |
| 跨组件信号 | resize 期间给面板打 `data-dock-resizing="1"`，供 Monaco/Markdown 预览冻结（防回流抖动） |
| 响应式 | ≤767px：浮动按钮列收进工具条；面板走 bottom 全屏 |

### 4.2 改哪些文件

- 新增：`web/src/components/workbench/{WorkbenchDock.tsx,.module.less,useWorkbenchDock.ts,types.ts}`
- 新增：`web/src/components/workbench/tabs/*.tsx`（四个空壳 tab）
- 改：`web/src/pages/.../EventTimeline` 所在会话页 —— 挂载 `WorkbenchDock` + 浮动按钮列
- 改：`web/src/api/client.ts` —— 若需要端点（阶段二起）

---

## 5. 阶段二：运行轨迹

### 5.1 数据源：**零新端点**

扁鹊已有完整事件流，轨迹直接投影它：

- 回填：`GET /api/v1/sessions/{id}/events?format=json&after={cursor}&limit=500`
  （`useSessionEvents.ts` 已有 `backfillEvents`，游标 = 最大事件 id）
- 增量：SSE `/api/v1/sessions/{id}/events`（已有 `?after=` 续传 + 指数退避重连）

**⚠️ 关键纪律：轨迹与对话流必须同源同游标**。若轨迹另开一条流，
会出现「对话里已见工具调用、轨迹里还没有」的**双源不一致**。
⇒ 轨迹面板**订阅 `sessionStore` 已有事件**，不自建流。

### 5.2 投影模型（`trajectoryModel.ts`，纯函数，可单测）

```ts
type TrajectoryKind =
  | 'user'      // 用户输入
  | 'assistant' // 助手正文 / 思考
  | 'tool'      // tool_call / tool_result / 受审执行
  | 'step'      // step_started / step_finished（专家环节）
  | 'approval'  // 审批请求与裁决
  | 'chain'     // 工作流节点 / 图执行
  | 'system';   // 其余（session_created / intent_routed / report_* …）
```

事件类型 → kind 的映射是**单源函数**（`trajectoryModel.ts`），
**不得**散落在各组件里各判一次。

每条轨迹行：

```ts
interface TrajectoryRow {
  id: string;            // `${event.id}` 或合成行 `__tool_call_only`
  kind: TrajectoryKind;
  occurredAt: number;    // ms
  durationMs?: number;   // step_finished / tool_result 可算
  title: string;
  detail?: string;
  isError: boolean;
  level: 'info' | 'warn' | 'error';
  payload?: Record<string, unknown>;
  eventIds: string[];    // 合成行聚合多事件
}
```

**合成行**：一个 `tool_call` + 若干 `tool_result` 合并为一行（按
`payload.call_id` 配对），避免账本里工具名与结果分两行。

### 5.3 四件套 + 指标

| 组件 | 职责 | 关键约束 |
|---|---|---|
| `TrajectoryTimeline` | 三泳道（user/assistant+step/tool+approval）横向时间轴 | **真时间轴**：用 `occurred_at` 实测时间，**不用估算时长**（Octop 的 duration 模式是瀑布图且时长是编的） |
| `TrajectoryLedger` | 事件清单表（虚拟滚动） | **必须虚拟化**（Octop 这块零虚拟化，是其性能热点） |
| `TrajectoryInspector` | 单事件详情 | 默认展开摘要；payload 折叠 |
| `TrajectoryMetricsBar` | 会话指标 | 口径单源，见下 |

指标口径（**单源**，`trajectoryModel.ts` 的 `aggregateMetrics`）：

| 指标 | 口径 | 依据事件 |
|---|---|---|
| 轮次 | `user` 类事件数 | 一问一答为一轮 |
| 步骤数 | distinct `step_id` 数 | **不是**事件总数（避免与「N steps」歧义，Octop 同屏两种口径） |
| 工具调用 | `tool_call` 事件数 | |
| 审批 | `approval_requested` 数 / 被拒数 | |
| 失败 | `level=error` 事件数 | |
| 耗时 | 首事件 → 末事件墙钟 | 实测，不估算 |

### 5.4 布局

```
WorkbenchDock
├── tab 栏（4 个 tab + 拖拽条）
└── 轨迹面板
    ├── TrajectoryMetricsBar      顶部指标条
    ├── TrajectoryTimeline        泳道时间轴（高 ~56px）
    └── split flex row
        ├── TrajectoryLedger      flex:1（虚拟滚动）
        └── TrajectoryInspector   flex:0 0 38%
```

**与对话流的联动**：轨迹与 `EventTimeline` 是**同一份事件的两种视图**，
不新建数据源。选中轨迹行时，若对应事件在对话流可视区内则高亮
（通过 `scrollIntoView` + flash，不强制跳转）。

---

## 6. 阶段三/四：页面终端

### 6.1 分层（照 Octop 最值得抄的一条）

| 层 | 职责 | **禁止** |
|---|---|---|
| `TerminalView.tsx` | xterm 实例创建/销毁/fit/按键 | **不认 WebSocket 存在** |
| `useTerminalSession.ts` | 连接生命周期、重连、尺寸、事件 | 不碰 DOM |

⇒ 传输层（本机 PTY / 目标主机 SSH）可互换，前端渲染层零改动。

### 6.2 协议（WebSocket）

```
ws://host/api/v1/console/terminal/ws?session_id=<uuid>&target=<local|host:port>
```

| 方向 | 帧 |
|---|---|
| C→S | `{"type":"input","data":"ls\n"}` / `{"type":"resize","cols","rows"}` / `{"type":"close"}` |
| S→C | `{"type":"session"|"history"|"output"|"exit"|"error"}` |

**⚠️ 逐字照搬 Octop 的三个已知缺陷，本仓必须修**：

1. **UTF-8 增量解码**。Octop 服务端 `data.decode("utf-8", errors="replace")`
   **逐块独立解码**（`terminal.py:360`，全仓无增量解码器）⇒ 3 字节 CJK
   字符被读边界切开就变 `U+FFFD` 乱码。
   ⇒ **本仓必须用增量解码器**（`utf8.NewDecoder` 携带 `[]byte` 残余），
   并加单测钉住「跨块多字节字符不乱码」。
2. **握手期尺寸补偿**。前端必须在 WS 未开时缓存 `pendingCols/pendingRows`，
   `onopen` 立刻补发 ⇒ 消除「后端 PTY 停在 80×24，用户已敲长命令」的错行。
3. **零尺寸拒绝**。`ResizeObserver` 回调里显式跳过 width/height 为 0
   （父容器 `display:none` 时 fit 会把终端压成 1 行）；激活 tab 时 80ms
   延迟重 fit。

**⚠️ 不照搬的另一个缺陷**：Octop 的 `terminalOutputBuffer` 用
`stripAnsi` **删掉所有 `\r`** ⇒ 进度条类原地刷新输出被拼成一条长文本。
⇒ 本仓缓冲**保留 `\r`** 或改用「保留原始字节、另存一份纯文本镜像」。

### 6.3 本机 PTY（阶段三）

- 依赖：`github.com/creack/pty`（MIT，POSIX；**真实发布版本，禁 replace**）。
  Windows 不支持 ⇒ 前端降级提示（Octop 后端 `terminal_supported()` 同样
  posix-only 但前端无提示，本仓**要补**）。
- 缺省硬关：配置段 `console.terminal.enabled`（**缺省 false**），
  「配置齐即激活」的纪律照 AGENTS.md——**显式开关**，不做「段存在即激活」。
- 权限：新增能力词 `console.terminal`（进 `internal/auth/rbac.go` 矩阵），
  **必须接生产消费点**（`rbac-check` 门禁会拦装饰性能力词）。
- 审计：会话创建/输入/退出留痕（`accesslog` / 审计链），**人与 LLM 的
  操作在审计面同源**，但**危险命令闸门只对 LLM 强制**——人接管是核心场景，
  闸门打断会破坏接管语义（人的行为靠审计而非阻断）。
- 生命周期：空闲超时（默认 30min）+ 会话数上限 + 单会话输出总量上限
  （防内存无限增长）。

### 6.4 目标主机 SSH（阶段四）

**复用 `terminalx` 既有能力，不重写 SSH**：
- 会话池 `tools/servers/terminalx/pool.go`（已有 TTL/持久会话）
- 危险命令闸门 `safety.go` + 审计 `audit.go`
- 文件操作 `file_manager`（read/write/delete/list/chmod，走 base64 stdin 编码）

⇒ 阶段四**不走 PTY 路径**，而是把 terminalx 的会话池经 WS 暴露给人。
**⚠️ 架构纪律**：`internal/terminal` 依赖 `service` 会形成
service→terminal→tools 的反向链。**正解**：终端能力收口在
`internal/service/terminal`（可依赖 `mcpclient` 调 terminalx 的 MCP 工具，
与 `hostdiag` 探针同款），**不直接 import `tools/sshx`**。

---

## 7. 阶段五：工作区（远端树 + 产物区）

### 7.1 远端文件树

- 数据源：terminalx `file_manager` 的 `list`（`ls -la`）⇒ **复用
  `securityx/parsers` 已有的 `ParseLSLong`**（`ls -la` 长格式解析器已存在，
  不重写）。
- 懒加载：单层列目录 + 前端组装树（与 Octop 同款，后端保持简单）。
- **路径安全**：远端路径由后端归一（白名单根 + 禁 `..`），**前端不得
  拼接 shell 片段**——所有路径经 `ShellQuote`（已有 `tools/sshx/shellquote.go`）。
- **只读面**：阶段五的远端树**只读**；写入仍走 terminalx 的审批闸门
  （人在页面上的写操作与 LLM 的写操作同闸门——与 §6.3 本机 PTY 的
  「人接管不阻断」口径**不同**，因为远端写会破坏被诊断系统，须拦）。
  ⇒ **口径分两处且必须写明理由**，否则后人会以为漏了。

### 7.2 产物区

- 复用**已有** IDL 端点：`ListSessionArtifacts` / `DownloadArtifact`
  （`idl/artifact.thrift` 已有，**零新增 IDL**）。
- 产物版本 diff 见 §8。

### 7.3 工作区变更失效信号（Octop 缺口的补齐）✅ 已落地

> Octop 全仓 `workspace_changed` 类信号 **0 命中** ⇒ agent 写完文件，
> 工作区树**必须手动刷新**才可见。

本仓**补上**，且**不新增后端事件类型**（事件词表在上游 agent-harness，加一个
类型要走上游发版流程）——改为**复用已有的 `tool_call` 事件**：

- 判定面收在**一个集合**（`components/workbench/workspace/workspaceEvents.ts` 的
  `WORKSPACE_MUTATING_TOOLS`）：哪些工具会改写目标机文件系统；
- ⭐ **不解析 args**：只要工具命中即失效（读文件也失效）。理由：① args 在事件面
  被截断（`CapToolArgs=500B`）⇒ 解析 action 可能被切掉而**静默漏判**；
  ② 读文件后多刷一次树，代价只是一次目录列举 ⇒ **误失效远优于漏失效**；
- 树失效 = 清空已加载的子节点 + 重载根目录（展开时按需重新拉）；
- 另配**手动刷新按钮**兜底（自动化之外的可靠通道）。

**为什么不上 `bq_event` 新事件类型**：事件词表单源于上游 `agent-harness`
（`eventbus.go`），本仓新增事件类型要么走上游发版（版本地板 + 发版流程），
要么在本地私开一套词表（⇒ 两个事实源）。复用已有事件的**工具名**是零成本的等价物。

---

## 8. 阶段六：改动 diff

### 8.1 artifact 版本 diff（纯前端）

`ArtifactVersionView` 已有 `seq`/`content`（下载端点按 version 取）。
⇒ 前端取两版内容做 diff。

**⚠️ diff 判据必须打在「真正被读取的量」上**：不能拿原始字节做子串匹配
判「文件改没改」（二进制格式会命中空闲页残留旧文本）。本仓 artifact
内容是文本内联（256KB 上限），可直接算行级 diff。

### 8.2 目标机文件改动 diff

需要**改前内容**才能算 diff ⇒ 后端须留痕：
- LLM 侧写操作已走 terminalx `file_manager write` ⇒ **在写之前存旧内容**
  （或存 hash + 旧版本引用）。
- 人侧写操作（阶段五只读，不涉及）。

⇒ **实现**：terminalx `file_manager` 的 `write` 分支在写前读旧内容落
`bq_event`（payload 含 path + 旧内容引用），前端据此算 diff。
**⚠️ 这会改动 terminalx 的既有行为** ⇒ 须确认不破坏 LLM 侧既有判据
（`file_manager` 的 schema 契约测试）。

---

## 9. 架构治理与门禁

| 项 | 动作 |
|---|---|
| policy `modules` | 登记 `terminal` 模块（id/roots/requires/owner） |
| policy `rules.web` | `web-fetch-client-only` 的 `scope_exclude` 增 WS 客户端文件 + 写拆除条件 |
| `rbac-check` | 新能力词 `console.terminal` **必须接生产消费点** |
| `api-body-types-check` | 新增端点的 post body 须受 IDL Req 类型约束 |
| `architecture-check` | 新模块依赖方向合规（terminal 不依赖 service/engine） |
| `ledger-sections-check` | §8.97 连续无缺口 |
| `web-lint` / `web-test` | 前端 eslint + vitest |
| `fmt-check` / `vet` / `test` | Go 门禁 |
| `console-build` + `go build` | **必须成对**（控制台 embed 进二进制，只跑一边=跑旧产物） |

**本机环境**：`CGO_ENABLED=0`（macOS 新 SDK 与 CLT linker 不兼容）。

---

## 10. 明确不做的事

| 不做 | 理由 |
|---|---|
| 照抄 Octop 的 duration 瀑布时间轴 | 它的时长是**按 payload 体积估算**的，不是测量 ⇒ 不可当性能数据 |
| 照抄 Octop 的「无 diff 路径清单」 | 那是 Octop 自身缺口，不是范式 |
| 照抄 Octop 的逐块 UTF-8 解码 | 会导致 CJK 乱码 |
| 照抄 Octop 的 Autopilot 无人值守执行 | 无审批、无 dry-run |
| 把工作区做成本机目录 | 与扁鹊远程诊断定位不符 |
| 引入前端 diff 库 | 先用行级 LCS 自实现（依赖地板纪律）；确有需要再评估 |

---

## 11. 相关文档

- `docs/OCTOP_RESEARCH.md` —— Octop 平台机制调研（2026-09）
- `docs/FRONTEND_DESIGN.md` —— 控制台前端设计约定
- `docs/PRODUCT_EVOLUTION_20261020.md` §8.97 —— 本批次台账

---

## 12. 增补（批次四百六十）：浮动能力栏 + 轨迹抽屉 + keep-alive 修复

> 台账：`docs/PRODUCT_EVOLUTION_20261020.md` §8.101。
>
> **背景**：本仓落地完 §2 的六阶段后，第二次实读 Octop 源码（v1.0.3b1）发现
> 三处形态差距，其中一处是**本仓自己的缺陷**（keep-alive）。

### 12.1 三层分工（增补后的最终形态）

```
会话页
├── 会话头 ──「工作台」总开关（管面板整体开/关 + 位置切换）
├── 对话列
├── 浮动能力栏（新增）── 终端 / 工作区 / 改动 / 运行轨迹（**逐能力一步直达**）
├── 停靠面板（right | bottom）── 终端 / 工作区 / 改动（3 个 tab）
└── 运行轨迹抽屉（新增，独立宽抽屉 ≈72vw）── 指标条 / 泳道时间轴 / 账本 | 检视
```

**分层的判据 = 「要多大 + 什么时候用」**：

| 层 | 能力 | 容器 | 判据 |
|---|---|---|---|
| 干预层（边看边动手） | 终端 / 工作区 / 改动 | 停靠面板 | 与对话同屏，需要边看边操作 |
| 复盘层（回头复盘） | 运行轨迹 | 独立宽抽屉 | 内部三栏，最小可用宽约 900px |
| 入口层 | — | 浮动能力栏 | 每个图标一步直达，带角标/禁用态 |

### 12.2 ⭐ 运行轨迹移出停靠面板

**Octop 是主动退役的，不是遗漏**：`useChatDockPanel.ts:44` 有
`ensureNoTrajectoryTab`，注释写明「pre-drawer trajectory」；`DockTab` 联合类型里
**根本没有 trajectory 这一支**。它改走 `TrajectoryDrawer`（antd Drawer，80vw）。

⇒ 本仓照此把轨迹从停靠面板的 tab 里**摘掉**，改走独立抽屉（`TrajectoryDrawer`）。

| 项 | 值 | 理由 |
|---|---|---|
| 宽度 | 72vw（窄屏 100%） | octop 的 80vw 在 1440px 屏上是 1152px，右侧几乎不留对话 |
| 正文 | 复用已有四件套（`TrajectoryPanel`） | **不改判据**，只换容器 |
| 数据源 | 仍是 `sessionStore.events` | 同源同游标（§5.1 纪律） |
| 账本/检视 | ≤1110px 视口改上下堆叠 | 抽屉内容 = 72% 视口，左右分栏在中屏会压扁 |

**迁移**：旧版本持久化的 `trajectory` tab 由 `readPersistedTabs()` 的
`WORKBENCH_TABS.includes()` 过滤**天然剔除**（不写额外迁移代码，但**有判据钉住**）。

**停靠面板的 tab 集合由 4 个减为 3 个**；缺省 tab 改为 `workspace`
（终端面是 admin 专属 + 缺省硬关，多数人打开面板时它不可用）。

### 12.3 ⭐ 浮动能力栏

对标 Octop 的 `chatFloatBtn` 列（`pages/Chat/index.tsx`）：

| 图标 | 动作 | 角标 | 禁用 |
|---|---|---|---|
| 终端 | 打开停靠面板并落到终端 tab | — | — |
| 工作区 | 打开停靠面板并落到工作区 tab | — | — |
| 改动 | 打开停靠面板并落到改动 tab | 改写类工具调用次数 | — |
| 运行轨迹 | 开独立宽抽屉 | — | 无会话时置灰 |

- **入口位置纪律**：四个能力全是**当前会话的上下文** ⇒ 入口跟着会话走，
  放对话右缘，不做全局入口、不收进设置页。
- **会话头仍留一个「工作台」总开关**：它管「面板整体开/关 + 位置切换」，
  与浮动栏的「逐能力直达」分工明确，**不重复同一动作**
  （Octop 的头栏与浮动栏能力重复，本仓不跟）。
- **改动角标与轨迹同源**：`sessionStore.events` 里改写目标机文件系统的工具调用
  次数（判定面收在 `workspaceEvents.ts` 的单一集合，与工作区失效信号同一判据）。
  ⭐ 报「次数」而非「文件数」——事件面只有调用、没有文件维度，
  报一个推算出来的文件数会是**编的**。
- 窄屏（≤767px）改横排工具条，**不隐藏**（隐藏 = 砍掉入口）。

### 12.4 ⭐⭐ keep-alive 是硬约束（本仓缺陷的修法）

**发现**：关闭工作台面板会**杀掉正在跑的终端进程**。链条逐段核实：

| 段 | 位置 | 行为 |
|---|---|---|
| 1 | `WorkbenchDock.tsx` 关闭态 `return` | 面板整体**不挂载** |
| 2 | `useTerminalSession.ts` cleanup | `wsRef.current?.close()` |
| 3 | `internal/terminal/server.go:176` | `defer m.Close(sessionID)` |
| 4 | `internal/terminal/session.go:275` | `s.cmd.Process.Kill()` |

⇒ 正在跑的命令被打断、scrollback 丢失，再打开是**全新 shell**。

**矛盾**：三处声明都写着相反的话——本文件 §4.1「关闭时保留 tab 元数据（不 remount）」、
`WorkbenchDock.tsx` 头注释「关闭面板**不卸载**（display:none）」、
`workbenchStore.ts` 注释「关闭面板**不卸载**子面板」。**声明与实现相反**。

**修法**（Octop 的 `ChatDockPanels` 正是这么做的）：

- 关闭态改为**挂载 + `display:none`**（槽位容器 `display:contents` ↔ `display:none`）；
- 但**「从未打开过」不挂载**（`everOpened` 闸）⇒ 首屏不背 xterm/Monaco 开销；
- **「结束终端会话」变成显式动作**（终端面板上的「断开」按钮），不再是「关面板」的副作用。

**判据**（`WorkbenchDock.test.tsx`，变异验证已做）：
「打开过再关闭 ⇒ 面板仍在 DOM 里（只是 `display:none`）」——把实现改回旧的
「关闭即卸载」，该用例**立刻变红**。

### 12.5 顺带修掉的两个小面

| 面 | 问题 | 修法 |
|---|---|---|
| `--fn-transition-fast` 用法 | 该变量展开成「时长 + 缓动函数」⇒ 再缀 `ease` ⇒ **整条声明被浏览器丢弃**（过渡静默失效） | 去掉 `ease` 后缀（`.workbench-handle` 与新增的浮动栏同款） |
| 停靠面板的 store 订阅 | 原为 `useWorkbenchStore()` 全量订阅 ⇒ 抽屉开关也会重渲染整棵会话树 | 改逐字段订阅（会话树里有 markdown 预览/iframe/图表，代价是数量级的） |

---

## 13. 增补（批次四百六十一）：每 tab 自适应宽度 + 浮窗态

> 台账：`docs/PRODUCT_EVOLUTION_20261020.md` §8.102。
>
> §12 落地后剩下的两项形态债：① 三个面板**共用一个宽度**（互相将就）；
> ② 面板只有「右侧 / 底部」两态，**没有「临时看一眼」的形态**。

### 13.1 每 tab 各自的宽度

**问题**：三个面板的需求宽度差一个量级——

| tab | 需求 | 理由 |
|---|---|---|
| 工作区（远端树） | ≈300px | 目录名 + 大小/时间列，窄栏反而省横向滚动 |
| 终端 | ≈520px | xterm 80 列（≈8px/列）+ 内边距，低于此会折行/错行 |
| 改动（产物 diff） | ≈640px | 两侧对照，每侧至少一行完整内容 + 行号列 |

共用一个宽度 ⇒ 拖宽终端就把工作区树撑成大空白，拉窄工作区就把终端压到错行。

**做法**（`TAB_MIN_WIDTH` + `store.tabWidths`）：

- 每个 tab 记**自己的宽度**（`tabWidths: Record<WorkbenchTabKind, number>`）；
- 切 tab ⇒ 右侧栏宽度切到该 tab 记的值；**低于该 tab 的最小可用宽则自动放大**；
- 用户拖过的宽度**按 tab 记**（拖终端不牵连工作区）；
- 迁移：旧版本只有一个全局宽度 ⇒ 用它给每个 tab 播种，再各自夹到下限
  （`readTabWidths()`，有判据钉住）。

**底部模式仍共用一个高度**（宽度才是矛盾面，高度三者同量级）。

### 13.2 浮窗态

面板位置从两态（右侧 / 底部）扩到三态（+ **浮窗**），对标 octop 的
`ChatDockPanelShell` popup 模式。

| 项 | 取值 | 理由 |
|---|---|---|
| 形态 | `position: fixed` 卡片 | 浮在对话之上，可拖到任意位置 |
| 拖动 | 按**标题栏**拖 | 标题栏是空白区，按 tab 按钮**不启动拖动**（否则点「关闭」会先把窗拖走） |
| 缩放 | 右下角 16×16 把手 | 不用原生 `resize`（与 Monaco/xterm 布局打架） |
| 遮罩 | **不加** | 浮窗的用途是「临时看一眼终端」⇒ 遮罩会把对话也挡掉 ⇒ 对话保持可交互 |
| z-index | 900 | 高于页面正文，**低于 antd 抽屉（1000）**⇒ 运行轨迹抽屉打开时仍在浮窗之上 |
| 全屏子态 | **不做** | 底部停靠已覆盖「要看大」；再加一个半吊子全屏只多一个记不住的快捷键 |

**拖拽纪律**与 `useDockResize` 同款：**拖拽期直接改 DOM style，pointerup 才进 state**
（否则每次 pointermove 都重渲染整棵会话树）。

**移动端强制 bottom**（`forceMode('bottom')` 不写持久化）⇒ 窄屏不会有浮窗。
