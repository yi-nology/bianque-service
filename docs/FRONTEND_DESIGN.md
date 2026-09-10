# 扁鹊 Web 控制台重构蓝图

> 状态：**已实施**（2026-09-08）。落地与蓝图一致：目录/组件/hooks/api/types 逐一同名，App.tsx 479→117 行，zustand 为唯一新增依赖，`applyEvent` 单入口 + `buildTimeline` 纯函数均按 §3 落地。§0"现状诊断"为重构前快照，保留作决策依据；后端为配合摘要/大字段瘦身同步做了 `SessionSummary` 投影与环节列表展示列裁剪。

## 0. 现状诊断

| 问题 | 证据 |
|---|---|
| 单文件巨石 | `web/src/App.tsx` 482 行，混合布局、审批卡片、状态色映射、SSE 消费、报告拉取、两个 Modal |
| 事件消费逻辑隐式分散 | `App.tsx:221-233` 用 `refetchTypes` 集合 + 遍历 events 的 useEffect 驱动审批建卡与详情重拉，与报告拉取 effect 互相纠缠，无法单测 |
| SSE 重连缺陷 | `useSessionEvents.ts:27-30` 依赖 EventSource 原生重连，不带 `?after=` 游标（后端 `bianque_api.go:92-113` 明确支持 after 回放）；断线后靠前端去重兜底，回放有 500 条上限 |
| WireEvent 缺字段 | 未声明 `step_id`，而 `internal/engine/eventbus/eventbus.go:18` 的 SSE 帧含该字段——丢失"事件↔步骤"关联能力 |
| 领域词表散落 | 状态色映射、审批状态文案、风险标签均为 App.tsx 组件内私有 |
| plan_report 双形态 | `App.tsx:152-156` 仅 `typeof === 'string'` 兼容，未结构化解析展示（后端是 `protocol.Report` JSON 串） |
| `@ant-design/x` 装而未用 | package.json 有依赖，src/ 零引用 |
| 重复类型 | `api.ts` 的 `StepView` 与 `StepRow` 字段完全相同 |

可保留资产：`api.ts` 信封解包与 7 个端点签名、SSE 游标/去重思想、L4 双确认交互（`App.tsx:76-93`）、vite 代理配置、暗色主题。

**硬约束**：`internal/console/console.go` 只路由 `/assets/:file`（单层、禁 `..` 与 `/`），因此 **vite 必须保持默认 `base: '/'` 与默认 `assetsDir: 'assets'`，严禁设置 `base: '/console/'`**，否则嵌入产物白屏。

## 1. 信息架构与页面布局

单页应用，不引入路由库；保留 `#approval=<id>` hash 深链（IM 卡片回链语义）。

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ Header 48px  扁鹊 · Linux 智能运维  [● SSE 已连接]      操作者:xx  [鉴权] [◐]  │
├───────────────┬──────────────────────────────────────────────────────────────┤
│ Sider 300px   │ SessionHeader（紧凑元信息条）                                  │
│               │  [running] web-3 load 飙高排查 · case_xxx · entry=incident    │
│ ┌───────────┐ │──────────────────────────────────────────────────────────────│
│ │ 会话 (20)  │ │                                                              │
│ │ [刷新][＋] │ │  EventTimeline（唯一滚动主区，自上而下）                        │
│ ├───────────┤ │  ├ ● 会话起点   incident · host=web-3        10:02:11         │
│ │▸报障 load..│ │  ├ ◆ 意图路由  → workflow/fault-chain · P1 · source=llm        │
││ ● running │ │  ├ ┌─ 专家会诊（并行 3 路）────────────────────────┐          │
││ ⏳ 待审批  │ │  │ │ [memory-analysis ✔ conf=high] [io-analysis ⟳]│          │
││ ✔ succeeded│ │  │ │ [network-analysis ✔]                        │          │
││ ✘ failed  │ │  ├ └──────────────────────────────────────────────┘          │
││           │ │  ├ ● workflow/log-analysis   时间线证据       ✔               │
││           │ │  ├ ⚠ 审批卡  L4 高危 · restart_service   [批准(二次)][驳回]    │
││           │ │  │    └ ▸ 方案详情(plan_report): 结论/步骤/回滚 结构化          │
││           │ │  ├ ● workflow/executor  执行 3 步          ✔               │
││           │ │  └ ★ 处理报告（succeeded → Markdown 渲染）                     │
│ └───────────┘ │──────────────────────────────────────────────────────────────│
│  [新建会话]    │ Composer  [补充信息 / 多轮续跑…                        ] [➤]  │
└───────────────┴──────────────────────────────────────────────────────────────┘
```

**信息层级**：
- **Header**：品牌、全局 SSE 连接状态、操作者、鉴权入口；（可选）明暗切换。
- **Sider**：会话列表为第一层级（标题/状态 Tag/case_id），置顶"新建"；列表 10s 轮询保留（多操作者场景）；待审批条目用金色圆点。
- **主区三段式**：元信息条（不可滚动）→ 时间线（滚动、自动吸底）→ Composer（不可滚动）。
- **审批卡内联在时间线事件位**（不设独立审批中心页）——审批语义是"流程中断点"，脱离上下文丢失叙事。后端无 ListApprovals 端点（IDL 仅按 id 查询），全局只能降级为 Header 待审批计数 Badge（可选增强）。
- **报告**：时间线终点报告卡（ReactMarkdown + remark-gfm）；（可选）"新窗口展开"全屏 Drawer。

## 2. 目录结构与组件树

```
web/src/
├── main.tsx                        # 入口：ConfigProvider(zhCN) + AntApp + App（主题收敛到 theme.ts）
├── App.tsx                         # 纯布局壳 + 深链处理，目标 <120 行
├── theme.ts                        # antd token/算法定义（新增）
├── styles.css                      # 全局样式：.chat-scroll/.report-md（精简保留）
├── types/
│   ├── api.ts                      # wire 类型：信封 + 全部 *View（与 idl/bianque.thrift 对齐）
│   └── domain.ts                   # 领域词表：状态/事件联合类型、PlanReport、TimelineItem
├── api/
│   ├── client.ts                   # fetch 封装：信封解包、ApiError、401 全局回调、超时
│   ├── sessions.ts                 # listSessions/createSession/getSession/injectInput
│   ├── approvals.ts                # getApproval/decide
│   └── reports.ts                  # getCaseReport（text 直出）
├── store/
│   └── sessionStore.ts             # zustand：会话域唯一 store（唯一新增依赖）
├── hooks/
│   ├── useSessionEvents.ts         # SSE：after 游标手动重连
│   ├── useSessionPolling.ts        # 会话列表轮询（10s）
│   └── useAutoScroll.ts            # 时间线吸底
├── components/
│   ├── layout/
│   │   ├── AppHeader.tsx
│   │   └── SessionList.tsx
│   ├── session/
│   │   ├── SessionHeader.tsx
│   │   ├── Composer.tsx            # @ant-design/x Sender
│   │   ├── CreateSessionModal.tsx
│   │   └── AuthModal.tsx
│   ├── timeline/
│   │   ├── EventTimeline.tsx       # 核心：TimelineItem[] → 渲染分派
│   │   ├── IntentRouteCard.tsx     # intent_routed
│   │   ├── SpecialistGroup.tsx     # 并行专家面板（网格）
│   │   ├── StepNode.tsx
│   │   ├── ApprovalCard.tsx        # 审批卡（含 L4 双确认）
│   │   ├── PlanReportView.tsx      # plan_report 结构化渲染
│   │   ├── NoticeNode.tsx          # dispatch_denied/report_violation 等杂项
│   │   └── ReportCard.tsx          # 终态 Markdown 报告
│   └── shared/
│       ├── StatusTag.tsx           # 状态→Tag（词表唯一出处）
│       └── RiskTag.tsx             # L1-L4 风险标签
└── utils/
    ├── timeline.ts                 # buildTimeline 纯函数（核心）
    └── planReport.ts               # JSON 串安全解析 + 归一
```

删除清单：`web/src/api.ts`（拆入 `api/`）、`web/src/useSessionEvents.ts`（迁入 `hooks/` 并演进）、`web/src/components/ChatFlowView.tsx`（被 `timeline/` 取代）、旧 `App.tsx` 全部业务段；`StepView`/`StepRow` 合并为一个。

```
App
├── AppHeader（connected, operator, onOpenAuth, pendingApprovalCount?）
├── SessionList（sessions, selectedId, onSelect, onCreate）
├── SessionHeader(session)
├── EventTimeline(items, approvals, onDecide)   ← store 驱动
│   ├── IntentRouteCard / SpecialistGroup / StepNode / NoticeNode
│   ├── ApprovalCard(approval, onDecide, busy)
│   │   └── PlanReportView(rawPlan, rawAssessment)
│   └── ReportCard(markdown)
├── Composer(sessionId, disabled)
├── CreateSessionModal / AuthModal
```

## 3. 状态管理：zustand 单 store

**决策：引入 zustand（^5，约 1KB，唯一新增依赖）；SSE 事件经单一 `applyEvent` 入口消费。**

- 备选 A（纯 useState + hooks）：App.tsx 已证明其上限——SSE 要同时驱动 3 处状态（审批 Map、详情 refetch、报告拉取），只能靠上层 useEffect 编排，不可单测。
- 备选 B（Context + useReducer）：事件流秒级 setEvents 会让订阅树整体重渲染；拆多 Context 样板多。
- zustand selector 粒度：SessionList 只订阅 `sessions`、时间线只订阅 `items`；reducer 纯函数可直测。

```ts
interface SessionState {
  sessions: SessionSummary[];
  selectedId: string | null;
  session: SessionView | null;
  steps: StepView[];
  events: WireEvent[];                      // 去重、按 id 升序、上限 1000
  approvals: Record<string, ApprovalView>;
  report: string | null;                    // null=未拉，''=拉取失败
  connected: boolean;

  setSessions(list: SessionSummary[]): void;
  selectSession(id: string | null): void;   // 重置该会话全部切片
  setDetail(d: SessionDetail): void;
  setEvents(events: WireEvent[]): void;
  setConnected(v: boolean): void;
  upsertApproval(a: ApprovalView): void;
  setReport(md: string | null): void;
  applyEvent(ev: WireEvent): void;          // 唯一"事件→状态"翻译器
}
```

数据流（单向）：

```
REST 拉取 ──► store.setDetail/setSessions ──┐
                                            ├──► utils/timeline.buildTimeline(...)
SSE 帧  ──► useSessionEvents ─► store.applyEvent ──┘
            （连接管理）        （upsertApproval / 触发 refetch / setReport）
用户操作 ──► api.decide/injectInput ─► 成功后回写 store ──► EventTimeline 渲染
```

`applyEvent` 取代现在 App.tsx 的两个 useEffect；副作用（refetchDetail / getApproval / getCaseReport）在 store 动作内直接调 api 层。

## 4. API 层与类型设计

**类型对齐：手写 types/，不做代码生成**——IDL 仅 11 个结构体且字段稳定，thrift→TS 生成无轻量链路，为 11 个 interface 引生成器是负收益。约定 `types/api.ts` 顶部注释声明"改 IDL 必须同步改本文件"，各 interface 注明 IDL 行号。

```ts
// types/api.ts —— 与 idl/bianque.thrift L11-115 一一对应
export interface Envelope<T> { code: number; message: string; data: T }
export interface SessionView { session_id: string; case_id: string; owner: string;
  entry: string; host: string; status: SessionStatus; current_step: string;
  title: string; final_report: string; trace_id: string }
export interface StepView { id: number; agent_slug: string; step_type: string;
  status: StepStatus; error: string }       // StepRow 并入，删除重复
export interface ApprovalView { /* IDL L78-93；plan_report/llm_risk_assessment 为 string */ }

// types/domain.ts —— 领域词表（eventbus.go L27-38 同源）
export type SessionStatus = 'created'|'running'|'waiting_approval'|'succeeded'|'failed'|'timed_out'|'cancelled';
export type StepStatus = 'created'|'running'|'waiting_approval'|'approved'|'rejected'|'expired'|'succeeded'|'failed';
export type EventType = 'session_created'|'intent_routed'|'dispatch_denied'|'step_started'
  |'step_finished'|'report_validated'|'report_violation'|'approval_requested'
  |'approval_decided'|'approval_expired'|'execution_dryrun'|'session_finished';

export interface WireEvent {
  id: number; type: EventType; level: 'info'|'warn'|'error';
  session_id: string; case_id?: string;
  step_id?: number;                         // 修正：SSE 帧实际携带
  payload?: Record<string, unknown>;
  occurred_at: string;
}
```

```ts
// api/client.ts
export class ApiError extends Error { status: number; code: number }
export function setUnauthorizedHandler(cb: () => void): void;   // 401 全局解耦
export function token(): string;  export function operator(): string;
export function setToken(v: string): void;  export function setOperator(v: string): void;
// request<T>：信封解包 + 10s AbortSignal 超时
export const get = <T>(url: string) => request<T>(url);
export const post = <T>(url: string, body: unknown) => request<T>(url, { method: 'POST', body: JSON.stringify(body) }); // 强制 JSON Content-Type
export const getText = (url: string) => /* report 专用，非信封 */;
```

端点签名与现 `api.ts` 保持一致（`listSessions / createSession / getSession / injectInput / getApproval / decide / getCaseReport`）。

**useSessionEvents 演进（修正重连缺陷）**：

```ts
export function useSessionEvents(sessionId: string | null): void;  // 直写 store
// new EventSource(`/api/v1/sessions/${id}/events?after=${cursor}`)
// es.onerror → close + 指数退避(1s→8s 封顶)后以 ?after=cursor 重建
// 收帧：cursor = max(cursor, ev.id)；去重追加，保留最近 1000 条
```

## 5. 事件流视图（核心难点）

### 5.1 双源融合模型

`GET /sessions/:id` 的 `steps[]` 是**权威骨架**，SSE events 提供**实时性与 steps 覆盖不到的语义**（intent_routed、approval_id、depth、confidence）。合并由纯函数完成：

```ts
export type TimelineItem =
  | { kind: 'session-start'; ev: WireEvent }
  | { kind: 'intent'; target: string; priority: string; reason: string; source: string; ev: WireEvent }
  | { kind: 'step-group'; title: string; depth: number; steps: StepNodeVM[] }   // 并行专家组
  | { kind: 'step'; node: StepNodeVM }
  | { kind: 'approval'; approval: ApprovalView }
  | { kind: 'notice'; level: 'warn'|'error'; text: string; ev: WireEvent }
  | { kind: 'report'; markdown: string };

export interface StepNodeVM {
  step: StepView; running: boolean;
  confidence?: string; evidenceCount?: number;  // 来自 report_validated payload
}

export function buildTimeline(
  session: SessionView, steps: StepView[], events: WireEvent[],
  approvals: Record<string, ApprovalView>, report: string | null,
): TimelineItem[];
```

融合规则：
1. 以 `events` 为主序（含 `step_id`、`occurred_at`），`steps` 按 id 提供骨架与终态。
2. `step_started {agent, depth}` 开节点；`depth` 相同的连续 specialist 步骤折叠进同一 `step-group`，渲染为并行网格——"多专家会诊"演示观感的关键。组标题按父环节语义区分：巡检（`workflow/system-patrol`）的并行子采集为「巡检采集」，故障链子诊断才是「专家会诊」（详情骨架缺失时回退「专家会诊」）。
3. `approval_requested {approval_id, risk_level, request_type}` **即时插卡**：先渲染占位（risk/type 来自 payload），`getApproval` 全量回来后补 plan/倒计时——SSE 一到就出卡，不等一次 RTT。
4. 刷新页面场景：SSE `after=0` 从头回放，时间线可完整重建；steps 中存在但事件缺失的步骤按 id 序追加兜底。

### 5.2 plan_report 解析

```ts
// utils/planReport.ts —— protocol.Report 的 TS 镜像
export interface PlanReport {
  agent_name: string; domain: string; symptom: string; conclusion: string;
  evidence: EvidenceVM[]; impact?: string;
  recommendation?: { action: string; steps: string[]; requires_execution: boolean; requires_approval: boolean };
  request_type?: string; risk?: string; rollback?: string; rollback_steps?: string[];
  needs_followup?: string[]; confidence: string; summary: string;
}
export function parsePlanReport(raw: unknown): PlanReport | null;
// 容错链：string → JSON.parse（剥 ```json 围栏）→ object 直用 → null
export function parseLlmAssessment(raw: unknown): Record<string, unknown> | null;
```

`PlanReportView` 渲染优先级：`conclusion` → `recommendation.steps`（有序列表）→ `evidence`（折叠明细）→ `rollback/rollback_steps`（红色提示区）→ 置信度/风险 Tag。parse 失败回退 `<pre>` 原文。

### 5.3 审批交互与刷新闭环（保留 L4 双确认语义）

```
点批准/驳回（L4 需输入短语「确认执行 {request_type}」）
  → api.decide(id, decision, operator, phrase)
  → 成功：api.getApproval(id) → store.upsertApproval
      · L4 首次批准：status 仍 pending → 提示"二次确认"
      · 终态：卡片翻转，按钮消失
  → 后端 SSE approval_decided → store.applyEvent
      · upsertApproval + refetchDetail（steps waiting_approval→approved）
  → session.status 到 succeeded && case_id → fetchReport → ReportCard
```

倒计时：`ApprovalCard` 用 `expires_at`（RFC3339）做本地剩余时间显示（`<60s` 变红），不做驱动刷新的轮询（超时由后端 sweep 推 `approval_expired` 收口）。

### 5.4 渲染分派

`EventTimeline` 无 props、全部从 store selector 取；`buildTimeline` 结果 useMemo。antd `<Timeline>` 分派：intent→IntentRouteCard（target/priority/source + 理由 + **决策树**：`payload.trace` 折叠展示，每层 tried/hit/miss——winner 绿、被 LLM 抢跑的词表命中琥珀、miss 灰；老事件/坏 payload 无树退化）；step-group→SpecialistGroup（自绘 grid 小卡片：agent 名 + 状态图标 + confidence，边框色表达 running/success/error，不用 antd Steps——步骤语义不符）；approval→ApprovalCard；report→ReportCard；其余→NoticeNode。自动吸底：新事件且用户未上滚 → scrollIntoView。

## 6. 视觉方向（antd 5 token，克制）

- **保持暗色默认**（运维控制台气质契合、投影效果佳），`theme.ts` 集中定义：

```ts
export const darkTheme: ThemeConfig = {
  algorithm: theme.darkAlgorithm,
  token: { colorPrimary: '#5b8ff6', borderRadius: 6,
    colorBgLayout: '#141414', fontSize: 13 },
  components: { Layout: { headerBg: 'rgba(255,255,255,0.04)' } },
};
```

- 状态色唯一出处 `StatusTag.tsx`：running=processing、waiting_approval=warning、succeeded=success、failed/timed_out=error、其余 default；approved=success、rejected/expired=error/default。风险色四级映射（L4 red / L3 orange / L2 gold / 其余 blue）。
- 密度：列表、卡片统一 `size="small"`；ID/case_id/agent_slug 用 monospace `Typography.Text code` 风格。
- 不引入新样式方案；`styles.css` 仅保留 `.chat-scroll`、`.report-md` 并补充 `.mono`。

## 7. 实施顺序（门禁：`cd web && pnpm build`；关键步加 `make console-build && make build-console` 冒烟 :8900/console）

1. **地基**：新增 `types/`、`api/` 三模块、`utils/planReport.ts`；旧 App.tsx 临时 re-import 验证类型等价，零行为变更。
2. **store 与 SSE**：`pnpm add zustand`（严禁 npm，同步提交 pnpm-lock.yaml）；`store/sessionStore.ts`、`hooks/useSessionEvents.ts`（after 重连 + step_id + 截断）、`hooks/useSessionPolling.ts`。
3. **时间线核心**（最大风险步，先做纯函数）：`buildTimeline`（fixture 可直测）→ `timeline/` 全部组件 + `shared/` 两 Tag。手工跑一条 fault-chain 会话核对并行组、审批卡、报告。
4. **布局壳**：新 App.tsx（布局 + `#approval=` 深链）、AppHeader、SessionList、SessionHeader、Composer（@ant-design/x Sender）、两个 Modal、theme.ts、main.tsx 收敛。二进制内嵌页全流程冒烟（新建→审批→报告→续跑→深链）。
5. **清理**：删除 `api.ts`、`useSessionEvents.ts`、`ChatFlowView.tsx`、旧业务段；`pnpm build`（tsc --noEmit 保证无死引用）+ `make build-console`。
6. **可选增强**（按演示价值排序，可独立砍掉）：Header 待审批 Badge → 亮暗切换 → execution_dryrun 节点 → 报告全屏 Drawer/复制 → 列表状态过滤。

## 8. 必须做 vs 可选增强

| 必须做（核心） | 可选增强 |
|---|---|
| types/api+domain、api/ 拆分、client 统一封装（401 回调/超时/JSON POST） | Go fixture→TS 类型快照守卫 |
| zustand store + applyEvent 单入口 | 亮暗切换 |
| useSessionEvents after 游标重连 + step_id 补齐 | 事件截断调优 |
| buildTimeline 纯函数 + step-group 并行专家面板 | execution_dryrun 节点 |
| ApprovalCard（L4 双确认 + expires 倒计时 + 占位即时出卡） | 审批 Badge、审批中心 Drawer |
| parsePlanReport 结构化渲染（含失败回退） | 报告全屏/复制 |
| Composer/Modal 组件化 + theme.ts 收敛 | 列表状态过滤 |

**约束重申**：全流程只用 pnpm；`package.json` 变更必须同步提交 `pnpm-lock.yaml`（console-build 前置 `pnpm install --frozen-lockfile`）；vite 配置不得改 `base`/`assetsDir`，否则 `internal/console/console.go` 的 `/assets/:file` 路由失配白屏。

## 9. 执行过程透明化（2026-09-08 增补）

在 §5 时间线基础上，把"任务执行命令 / 思考过程 / 每步结果"全部上页面：

- **agentkit**（~/my_project/lacus/agentkit，本地 replace）：agentrun 新增 `EventReasoning`（透出 eino `schema.Message.ReasoningContent`，即模型思考）；`tool_call` 事件补 `Args`（此前参数一直没上流）。
- **调度器**：OnEvent 转发 `reasoning`（text 截 2000）/带参 `tool_call`（args 截 500）/`tool_result`（result 提到 2000）。
- **IDL**：`StepView.report`（protocol.Report JSON 串）；`repo.ListStepsBySession` 的 Select 补 `report_json`（原列裁剪把它裁掉了）；views.go 填肉。
- **前端**：`ObservationVM`（thought/tool-call/tool-result/execution 四态）归附到所属步骤节点；开放中的专家组观测进组合并流（SpecialistGroup「执行过程」）；单步骤在 StepNode「执行过程」折叠；执行命令渲染为 `$ cmd` 终端块；每个步骤/专家组成员都有「本步结果/专家报告」结构化折叠。
- **归附规则**：观测事件按 step_id 找节点；找不到但详情骨架有该步骤（execute 链路不发 step_started）时就地建卡；真孤儿降级弱化单行。

## 10. 易用性优化（2026-09-08 增补二）

围绕"审批触达"核心工作流（全前端，无后端改动）：

- **会话列表过滤**：Segmented 四态（全部/待审批/进行中/已结束，带计数）；"全部"视图下待审批永远置顶。
- **Header 待审批直达**：徽标显示跨会话待审批数（从列表 sessions 派生），点击选中最早挂起的待审批会话。
- **审批卡自动定位**：打开 waiting_approval 会话时，时间线自动滚到首个待审批卡（居中）并金色脉冲高亮一次（`.approval-flash`），不再底部翻找；`locatedRef` 保证每会话只定位一次。
- **效率小件**：处理报告一键复制 Markdown（clipboard API + execCommand 降级）；case_id / approval_id 点击复制；Composer 按会话状态切换提示（终态会话明示"将重新触发一轮编排"）；运行中会话的空时间线显示"引擎编排中"加载态。

## 11. 审批卡可读性（2026-09-08 增补三）

- **LLM 风险评估结构化**：`llm_risk_assessment` 即 change-control 风控 agent 的 protocol.Report（scheduler.go `json.Marshal(ccReport)`），改用 PlanReportView 渲染（结论/影响/步骤/证据/回滚/标签）；异常形态回退美化 JSON。rawText 兜底升级：可 parse 的字符串先美化再输出。
- **决策时间**：审批卡终态显示 `决策人 · 决策时间（decided_at）· 备注`。

## 12. 执行面语义修复（2026-09-08 增补四，后端）

RealRun 此前把 shell 工具的"有返回文本"当执行成功——远端不可达（success=false, error=HOST_UNREACHABLE）也记 `execution_result`，会话假成功收敛。现按 terminal-assistant MCP 契约解析返回（信封 content[0].text 内层 JSON，兼容直返形态）：成败以 `success`/`exit_code` 为准；`execution_result/error` 事件发布真实 stdout/stderr；无结构化结果按失败收口（宁可误报失败，不做假成功）。单测覆盖成功（信封/直返）、exit≠0、HOST_UNREACHABLE、纯文本不可解析五态（executors/realrun_test.go）。
