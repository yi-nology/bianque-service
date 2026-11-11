# 控制台适配后端能力 实施计划（批次五百五十六）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 先把会话页的派生逻辑从 `utils/` 搬进 `runtime/projections/` 单层（视图只读投影，不再自己 import 派生工具），再把 5 项后端已实现但界面无出口的能力（评测取消 / 主机预检 / 路由编辑 / 会话分叉 / 反馈列表）接进控制台。

**Architecture:** 架构部分是**纯移动 + 依赖收敛**——把 `utils/` 下的派生逻辑搬到 `runtime/projections/`（纯函数，行为等价，由既有测试随迁钉住），视图改为只读投影；最后加 grep 门禁钉死「视图不得直接 import 派生工具」。

> ⚠️ **实测口径修正（2026-11-11，用户裁定）**：原设计稿写「5 套渲染器各自派生、同一概念 3–5 份实现」——**实测不成立**。
> 每个派生函数（`buildTimeline`/`buildStepTree`/`buildThoughtStream`/`buildExecTimeline`/
> `buildWaterfall`/`regionActivities`）**都只有 1 处定义**，各渲染器本来就共享同一实现；
> 唯二处 `buildRounds` 是**同名不同义**（`ObservationVM`→`RoundVM` vs `TimelineItem`→`RoundSegment`），
> 是巧合撞名而非重复实现。
> ⇒ 本批收益是**依赖方向收敛 + 门禁防回退**，**不是**「消除重复实现」。**不新建平行状态**：`sessionStore` 已经是聚合态（`events`/`steps`/`approvals`/`metrics`/`unknownKinds`），投影是「store 字段 → 视图模型」的纯函数。能力部分是**纯增量**——五个后端端点的 IDL 类型与生成件**已全部存在**，故不动 IDL、不跑 `idl-gen`/`ts-gen`，只加 API 客户端函数 + UI 出口 + 组件级测试。

**Tech Stack:** TypeScript（React 18 + antd 5 + zustand 5）、vitest、Go 1.x（仅门禁用，`CGO_ENABLED=0`）、thrift（生成件，本轮**零 IDL 改动**）

## Global Constraints

- 批次号：**批次五百五十六**（`BATCHES.md` 已领用，状态「进行中」）。**不新领批次号**。
- 本机所有 go 命令**一律带 `CGO_ENABLED=0`**（macOS SDK 27 + CLT linker 不兼容）。
- 前端 wire 类型是生成件：`web/src/types/api/`（除 `envelope.ts`）由 `make ts-gen` 生成，**禁手编**；改 IDL 必须 `make idl-gen && make ts-gen` 成对跑。**本计划零 IDL 改动 ⇒ 不跑这两步**。
- 改 `web/` 后 `make console-build` 与 `CGO_ENABLED=0 go build ./...` 必须**成对**跑（控制台 embed 进二进制，只跑一边=跑旧产物）。
- 提交纪律：一律 `git add <明确路径>`，**禁 `git add -A`**（多会话共用工作树，实弹撞车在案）。每个 Task 一次提交。提交前 `git diff --cached --stat` 复核无夹带。
- 并行会话共享工作树：提交前 `git status --short` 核对；**不动未跟踪的 `ossync` 文件**（并行会话产物）。
- **行为等价判据**：投影搬迁是**纯移动**不是重写。任何投影输出差异 ⇒ **判回归**，不是「顺手优化」。
- **不新建平行状态**：`sessionStore` 已是聚合态。投影签名一律吃 store 的现成字段，
  **不得**在投影里另存事件全集（那会把「N 套派生」从代码层挪到状态层，问题原地不动）。
- **先转调、后搬实现**：任何一次搬迁都先写「转调版 + 等价性测试」，等价后再搬实现体。
  这样任何时刻只有一份真实现，不会出现两份逻辑漂移。
- **诚实性纪律**：后端语义与 UI 文案必须一致（如评测取消是「当前案例跑完即停」≠「立即终止」）。
- 前端请求体必须 `satisfies Partial<XxxReq>` 约束（`api-body-types-check` 门禁拦截）。

---

## 已知事实（撰写时实测，执行时仍须复读源文件确认）

| 事实 | 位置 |
|---|---|
| `buildTimeline(session, steps, events, approvals, report)` — 5 参 | `web/src/utils/timeline/assemble.ts:52` |
| `buildTimeline` 调用点 | `web/src/components/timeline/EventTimeline.tsx:113` |
| `buildRounds(items: ObservationVM[], usageByIteration?)` — 观测流轮次 | `web/src/utils/rounds.ts:13` |
| `buildRounds(items: TimelineItem[], finished: WireEvent[])` — 对话流轮段 | `web/src/utils/timeline/rounds.ts:87` |
| ↑ **两个 `buildRounds` 签名与语义都不同**（前者按 agent/iteration 分轮，后者按对话流条目分段）⇒ **不是重复实现，是同名不同义** | 两者产出类型 `RoundVM` vs `RoundSegment` 结构完全不同 |
| `buildStepTree(steps, events)` | `web/src/utils/stepTree.ts:87` |
| `buildThoughtStream(events, steps, deltas, thinkSpans)` | `web/src/utils/thoughtStream.ts:41` |
| `buildExecTimeline(steps)` | `web/src/utils/execTimeline.ts:76` |
| `BrainView` 1392 行，含 SVG 几何/回放引擎/瀑布/统计四种职责 | `web/src/components/session/BrainView.tsx` |
| store 已是聚合态（`events`/`steps`/`approvals`/`metrics`/`unknownKinds`） | `web/src/store/sessionStore.ts:73-102` |

---

## 文件结构

| 文件 | 责任 |
|---|---|
| `web/src/runtime/projections/conversation.ts` | **新增**：对话流条目投影（承 `utils/timeline/assemble.ts`） |
| `web/src/runtime/projections/steps.ts` | **新增**：环节树投影（承 `utils/stepTree.ts`） |
| `web/src/runtime/projections/thought.ts` | **新增**：思维流投影（承 `utils/thoughtStream.ts`） |
| `web/src/runtime/projections/trajectory.ts` | **新增**：执行时间线投影（承 `utils/execTimeline.ts`） |
| `web/src/runtime/projections/brain.ts` | **新增**：脑区活动 + 病灶链投影（承 `utils/brain.ts`） |
| `web/src/runtime/projections/waterfall.ts` | **新增**：瀑布时序投影（承 `utils/waterfall.ts`） |
| `web/src/runtime/projections/index.ts` | 改：门面导出新增投影 |
| `scripts/check-legacy-projection-paths.sh` | **新增**：grep 门禁，钉死视图不得直接 import 派生工具 |
| `web/src/api/evals.ts` | 改：加 `cancelEvalRun` |
| `web/src/api/sessions.ts` | 改：加 `forkSession` |
| `web/src/api/feedback.ts` | 改：加 `listFeedback` |
| `web/src/components/admin/EvalsView.tsx` | 改：运行行加「停止」 |
| `web/src/components/session/CreateSessionModal.tsx` | 改：主机预检入口 |
| `web/src/components/admin/WebhooksView.tsx` | 改：告警路由行加「编辑」 |
| `web/src/components/session/SessionHeader.tsx` | 改：分叉入口 |
| `web/src/components/admin/FeedbackView.tsx` | **新增**：反馈列表页 |
| `web/src/routes.ts` | 改：注册 `feedback` 页 |

---

## Part 1 — 架构重构（派生收敛到投影单层）

### Task 1: `conversation` 投影（承 `utils/timeline/assemble.ts`）

**Files:**
- Create: `web/src/runtime/projections/conversation.ts`
- Create: `web/src/runtime/projections/conversation.test.ts`
- Read-only reference: `web/src/utils/timeline/assemble.ts`（582 行，`buildTimeline`）

**Interfaces:**
- Consumes: store 现成字段 `session`/`steps`/`events`/`approvals`/`report`
- Produces: `export function conversationItems(input: ConversationInput): TimelineItem[]`

```ts
export interface ConversationInput {
  session: SessionView | null;
  steps: StepView[];
  events: WireEvent[];
  approvals: Record<string, ApprovalView>;
  report: string | null;
}
```

**迁移期策略：先转调、后搬实现。**
1. 先写 `conversation.ts`，内部**转调**现行 `buildTimeline`（不复制逻辑）；
2. 用**等价性测试**把「新投影输出」与「旧 `buildTimeline` 输出」逐条比对；
3. 确认等价后，才把实现体搬进 `conversation.ts` 并删旧文件、旧 barrel 转调新投影。

- [x] **Step 1: 写等价性测试**

```ts
// web/src/runtime/projections/conversation.test.ts
import { describe, expect, it } from 'vitest';
import { conversationItems } from './conversation';
import { buildTimeline } from '../../utils/timeline/assemble';
import type { SessionView, StepView, ApprovalView } from '../../types/api';
import type { WireEvent } from '../../types/domain';

const session = { session_id: 's1', status: 'running' } as unknown as SessionView;

const ev = (id: number, type: string, payload: Record<string, unknown> = {}): WireEvent =>
  ({ id, type, level: 'info', session_id: 's1', occurred_at: `2026-01-01T00:00:${String(id).padStart(2, '0')}`, payload });

describe('conversationItems 与旧 buildTimeline 等价', () => {
  it('同一输入 ⇒ 逐条等价', () => {
    const steps = [{ id: 1, seq: 1, status: 'running', agent_slug: 'obs' }] as unknown as StepView[];
    const events = [
      ev(1, 'user_input', { text: '查一下磁盘' }),
      ev(2, 'step_started', { step_id: 1, agent_slug: 'obs' }),
      ev(3, 'reasoning', { text: '思考中', iteration: 1 }),
      ev(4, 'text', { text: '好的' }),
      ev(5, 'step_finished', { step_id: 1 }),
    ];
    const approvals = {} as Record<string, ApprovalView>;
    const old = buildTimeline(session, steps, events, approvals, null);
    const neu = conversationItems({ session, steps, events, approvals, report: null });
    expect(neu.length).toBe(old.length);
    expect(JSON.stringify(neu)).toBe(JSON.stringify(old));
  });

  it('session 为 null ⇒ 空数组（与旧实现一致）', () => {
    const neu = conversationItems({
      session: null, steps: [], events: [ev(1, 'text', { text: 'x' })], approvals: {}, report: null,
    });
    expect(neu).toEqual([]);
  });
});
```

- [x] **Step 2: 跑测试确认失败**

Run: `cd web && pnpm vitest run src/runtime/projections/conversation.test.ts`
Expected: FAIL — `Cannot find module './conversation'`

- [x] **Step 3: 写 `conversation.ts`（转调版）**

```ts
// web/src/runtime/projections/conversation.ts
// 对话流投影（批次五百五十六 P3-b）。
//
// 本文件是「对话流条目」的唯一派生点。此前 `utils/timeline/assemble.ts` 的
// `buildTimeline` 是唯一实现，但**调用面在视图里**（EventTimeline 直接 import 派生
// 工具）⇒ 视图层与派生层耦合，投影单层无从谈起。
//
// 迁移期策略：**先转调、后搬实现**。转调版保证任何时刻只有一份真实现；
// 等价性测试钉住行为不变后，才把实现体搬进来并删旧文件。
import type { ApprovalView, SessionView, StepView } from '../../types/api';
import type { TimelineItem, WireEvent } from '../../types/domain';
import { buildTimeline } from '../../utils/timeline/assemble';

export interface ConversationInput {
  session: SessionView | null;
  steps: StepView[];
  events: WireEvent[];
  approvals: Record<string, ApprovalView>;
  report: string | null;
}

export function conversationItems(input: ConversationInput): TimelineItem[] {
  const { session, steps, events, approvals, report } = input;
  if (!session) return [];
  return buildTimeline(session, steps, events, approvals, report);
}
```

- [x] **Step 4: 跑等价性测试确认通过**

Run: `cd web && pnpm vitest run src/runtime/projections/conversation.test.ts`
Expected: PASS

- [x] **Step 5: 跑前端全量确认无回归**

Run: `cd web && pnpm test && pnpm lint`
Expected: 全绿（既有用例不得变红）

- [x] **Step 6: 提交（转调版）**

```bash
git add web/src/runtime/projections/conversation.ts web/src/runtime/projections/conversation.test.ts
git diff --cached --stat
git commit -m "feat(web): conversation 投影转调版+与旧 buildTimeline 等价性测试（批次五百五十六 P3-b）"
```

- [x] **Step 7: 搬实现体并切调用面**

1. 把 `utils/timeline/assemble.ts` 的实现体搬进 `conversation.ts`（改 import 路径）；
2. 删 `web/src/utils/timeline/assemble.ts`；
3. `web/src/utils/timeline/index.ts` 的 `export { buildTimeline } from './assemble';`
   改为转调新投影（保持对外名字不变 ⇒ 调用点零改动，回归面收窄到新投影内部）；
4. `EventTimeline.tsx:113` 改为从 `runtime/projections` 取 `conversationItems`；
5. 跑等价性测试 + 全量前端测试。

- [x] **Step 8: 提交（实现搬迁）**

```bash
git add web/src/runtime/projections/conversation.ts web/src/utils/timeline/assemble.ts web/src/utils/timeline/index.ts web/src/components/timeline/EventTimeline.tsx
git diff --cached --stat
git commit -m "refactor(web): buildTimeline 实现体搬入 conversation 投影，视图改读投影（批次五百五十六 P3-b）"
```

---

### Task 2: `steps` 投影（承 `utils/stepTree.ts`）

**Files:**
- Create: `web/src/runtime/projections/steps.ts`
- Create: `web/src/runtime/projections/steps.test.ts`
- Modify: `web/src/utils/stepTree.ts`（实现体搬出后转调）
- Modify: `web/src/components/timeline/EventTimeline.tsx`（改读投影）

**Interfaces:**
- Consumes: `steps: StepView[]`、`events: WireEvent[]`
- Produces: `export function stepTree(steps: StepView[], events: WireEvent[]): StepTreeVM[]`

注意：`utils/stepTree.ts` 另有两个导出 `buildTreeFind` / `treeContextOf`——
它们是**树视图的文本索引**（⌘F 查找用），与「树结构」是不同关注点，**同批搬入**
`steps.ts`（同一文件职责：环节树的全部派生）。

- [x] **Step 1: 写等价性测试**

```ts
// web/src/runtime/projections/steps.test.ts
import { describe, expect, it } from 'vitest';
import { stepTree, treeFindIndex } from './steps';
import { buildStepTree, buildTreeFind } from '../../utils/stepTree';
import type { StepView } from '../../types/api';
import type { WireEvent } from '../../types/domain';

const steps = [
  { id: 1, seq: 1, status: 'succeeded', agent_slug: 'obs', parent_step_id: 0 },
  { id: 2, seq: 2, status: 'succeeded', agent_slug: 'plan', parent_step_id: 1 },
] as unknown as StepView[];

const events = [
  { id: 1, type: 'llm_usage', level: 'info', session_id: 's', occurred_at: '', step_id: 1, payload: { prompt_tokens: 10 } },
] as unknown as WireEvent[];

describe('stepTree 与旧 buildStepTree 等价', () => {
  it('同一输入 ⇒ 结构等价', () => {
    const old = buildStepTree(steps, events);
    const neu = stepTree(steps, events);
    expect(JSON.stringify(neu)).toBe(JSON.stringify(old));
  });
  it('孤儿环节提升为根，不丢数据', () => {
    const orphan = [{ id: 9, seq: 1, status: 'succeeded', agent_slug: 'x', parent_step_id: 999 }] as unknown as StepView[];
    expect(stepTree(orphan, []).length).toBe(1);
  });
});

describe('treeFindIndex 与旧 buildTreeFind 等价', () => {
  it('同一输入 ⇒ 索引等价', () => {
    const roots = buildStepTree(steps, events);
    const old = buildTreeFind([], roots, '尾报');
    const neu = treeFindIndex([], stepTree(steps, events), '尾报');
    expect(neu.texts).toEqual(old.texts);
    expect(neu.stepIdx.get(1)).toBe(old.stepIdx.get(1));
    expect(neu.tailIdx).toBe(old.tailIdx);
  });
});
```

- [x] **Step 2: 跑测试确认失败**

Run: `cd web && pnpm vitest run src/runtime/projections/steps.test.ts`
Expected: FAIL — `Cannot find module './steps'`

- [x] **Step 3: 写 `steps.ts`（转调版）**

```ts
// web/src/runtime/projections/steps.ts
// 环节树投影（批次五百五十六 P3-b）。
//
// 承 `utils/stepTree.ts`：按 parent_step_id 建树，观测/用量按 step_id 归附，
// 父环节缺失的孤儿提升为根（详情与事件不一致时不丢数据）。
//
// 本文件同时承载树视图的文本索引（buildTreeFind）——它与树结构同源，
// 拆到两处会让「渲染序」与「查找序」漂移（按 Enter 高亮错卡）。
import type { StepView } from '../../types/api';
import type { StepTreeVM, TimelineItem, WireEvent } from '../../types/domain';
import { buildStepTree, buildTreeFind, type TreeFindIndex } from '../../utils/stepTree';

export function stepTree(steps: StepView[], events: WireEvent[]): StepTreeVM[] {
  return buildStepTree(steps, events);
}

export function treeFindIndex(
  ctx: TimelineItem[],
  roots: StepTreeVM[],
  tailText?: string,
): TreeFindIndex {
  return buildTreeFind(ctx, roots, tailText);
}

export type { TreeFindIndex };
```

- [x] **Step 4: 跑等价性测试 + 全量**

Run: `cd web && pnpm vitest run src/runtime/projections/steps.test.ts && pnpm test`
Expected: PASS + 全绿

- [x] **Step 5: 提交（转调版）**

```bash
git add web/src/runtime/projections/steps.ts web/src/runtime/projections/steps.test.ts
git diff --cached --stat
git commit -m "feat(web): steps 投影转调版+与旧 buildStepTree 等价性测试（批次五百五十六 P3-b）"
```

- [x] **Step 6: 搬实现体并切调用面**

1. 把 `utils/stepTree.ts` 实现体搬进 `steps.ts`；
2. `utils/stepTree.ts` 改为转调 `runtime/projections/steps`（保持导出名字不变）；
3. `EventTimeline.tsx:149` 改读 `stepTree(steps, throttledEvents)`；
4. 跑全量前端测试。

- [x] **Step 7: 提交**

```bash
git add web/src/runtime/projections/steps.ts web/src/utils/stepTree.ts web/src/components/timeline/EventTimeline.tsx
git diff --cached --stat
git commit -m "refactor(web): 环节树派生搬入 steps 投影，视图改读投影（批次五百五十六 P3-b）"
```

---

### Task 3: `thought` 投影（承 `utils/thoughtStream.ts`）

**Files:**
- Create: `web/src/runtime/projections/thought.ts`
- Create: `web/src/runtime/projections/thought.test.ts`
- Modify: `web/src/utils/thoughtStream.ts`（实现体搬出后转调）
- Modify: `web/src/components/timeline/ThoughtStream.tsx`、`web/src/components/timeline/EventTimeline.tsx`

**Interfaces:**
- Consumes: `events: WireEvent[]`、`steps: StepView[]`、`deltas`、`thinkSpans`
- Produces: `export function thoughtStream(input: ThoughtInput): ThoughtStreamItem[]`

```ts
export interface ThoughtInput {
  events: WireEvent[];
  steps: StepView[];
  deltas?: Record<string, DeltaBucket>;
  thinkSpans?: Record<string, ThinkSpan>;
}
```

**⚠️ 循环依赖风险**：`utils/thoughtStream.ts` 从 `store/sessionStore` import
`deltaKey`/`DeltaBucket`/`ThinkSpan`，而 store 会 import 投影 ⇒ 若投影再 import store，
形成环。处置：投影**只吃类型**（`import type`），不 import store 的值；
`deltaKey` 是纯函数但住在 store 里 ⇒ 搬进 `runtime/projections/thought.ts` 或
`utils/thoughtStream.ts` 的类型旁。**执行时先读 `utils/thoughtStream.ts` 头部确认实际 import**，
按实际处置，但**判据不变：投影不得 import store 的运行时值**。

- [x] **Step 1: 写等价性测试**

```ts
// web/src/runtime/projections/thought.test.ts
import { describe, expect, it } from 'vitest';
import { thoughtStream } from './thought';
import { buildThoughtStream } from '../../utils/thoughtStream';
import type { StepView } from '../../types/api';
import type { WireEvent } from '../../types/domain';

const steps = [{ id: 1, seq: 1, status: 'succeeded', agent_slug: 'obs' }] as unknown as StepView[];
const events = [
  { id: 1, type: 'reasoning', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:01', step_id: 1, payload: { text: '思考', iteration: 1 } },
] as unknown as WireEvent[];

describe('thoughtStream 与旧 buildThoughtStream 等价', () => {
  it('同一输入 ⇒ 逐条等价', () => {
    const old = buildThoughtStream(events, steps);
    const neu = thoughtStream({ events, steps });
    expect(JSON.stringify(neu)).toBe(JSON.stringify(old));
  });
});
```

- [x] **Step 2: 跑测试确认失败**

Run: `cd web && pnpm vitest run src/runtime/projections/thought.test.ts`
Expected: FAIL — `Cannot find module './thought'`

- [x] **Step 3: 写 `thought.ts`（转调版）**

```ts
// web/src/runtime/projections/thought.ts
// 思维流投影（批次五百五十六 P3-b）。
//
// 承 `utils/thoughtStream.ts`：跨步骤抽取全部 reasoning（按事件 id 升序 = 发生序），
// 归附所属环节的 agent slug；孤儿（环节骨架缺失）保留原 payload agent 不丢数据。
//
// ⚠️ **只 import 类型，不 import store 的运行时值**：store 会 import 投影层，
// 投影若 import store 的值 ⇒ 循环依赖（模块初始化顺序不确定 ⇒ 偶发 undefined）。
import type { StepView } from '../../types/api';
import type { WireEvent } from '../../types/domain';
import { buildThoughtStream, type ThoughtStreamItem } from '../../utils/thoughtStream';

export interface ThoughtInput {
  events: WireEvent[];
  steps: StepView[];
  deltas?: Record<string, unknown>;
  thinkSpans?: Record<string, unknown>;
}

export function thoughtStream(input: ThoughtInput): ThoughtStreamItem[] {
  return buildThoughtStream(
    input.events,
    input.steps,
    input.deltas as never,
    input.thinkSpans as never,
  );
}

export type { ThoughtStreamItem };
```

- [x] **Step 4: 跑等价性测试 + 全量**

Run: `cd web && pnpm vitest run src/runtime/projections/thought.test.ts && pnpm test`
Expected: PASS + 全绿

- [x] **Step 5: 提交（转调版）**

```bash
git add web/src/runtime/projections/thought.ts web/src/runtime/projections/thought.test.ts
git diff --cached --stat
git commit -m "feat(web): thought 投影转调版+与旧 buildThoughtStream 等价性测试（批次五百五十六 P3-b）"
```

- [x] **Step 6: 搬实现体并切调用面**

1. 把 `utils/thoughtStream.ts` 实现体搬进 `thought.ts`；
2. `utils/thoughtStream.ts` 改为转调 `runtime/projections/thought`；
3. `ThoughtStream.tsx:149` 与 `EventTimeline.tsx:440` 改读 `thoughtStream(...)`；
4. 跑全量前端测试。

- [x] **Step 7: 提交**

```bash
git add web/src/runtime/projections/thought.ts web/src/utils/thoughtStream.ts web/src/components/timeline/ThoughtStream.tsx web/src/components/timeline/EventTimeline.tsx
git diff --cached --stat
git commit -m "refactor(web): 思维流派生搬入 thought 投影，视图改读投影（批次五百五十六 P3-b）"
```

---
### Task 4: `trajectory` / `brain` / `waterfall` 三投影（大脑观测台拆分）

**Files:**
- Create: `web/src/runtime/projections/trajectory.ts`
- Create: `web/src/runtime/projections/brain.ts`
- Create: `web/src/runtime/projections/waterfall.ts`
- Create: `web/src/runtime/projections/brain.test.ts`
- Modify: `web/src/utils/execTimeline.ts`、`web/src/utils/brain.ts`、`web/src/utils/waterfall.ts`（转调）
- Modify: `web/src/components/session/BrainView.tsx`（改读投影）
- Modify: `web/src/components/timeline/EventTimeline.tsx`（`buildExecTimeline` 调用点）

**Interfaces:**
- Produces:
  - `export function execTimeline(steps: ExecStepLike[] | undefined): ChartSpecVM | null`
  - `export function brainRegions(events: WireEvent[]): RegionStats[]`（**函数名以 `utils/brain.ts` 实际导出为准**）
  - `export function waterfallModel(events: WireEvent[]): WaterfallModel`（同上）

**⚠️ `utils/brain.ts`（852 行）与 `utils/waterfall.ts`（199 行）的实际导出面较大**
⇒ 搬迁时**逐个导出函数**过一遍，每个都写等价性测试或随迁既有测试，
**不整目录复制**（整目录复制会把「搬家」变成「复制」，旧文件删不掉 ⇒ 两份实现并存，
正是本批要消灭的问题）。

**BrainView 拆分**（1392 行 → 目标 ≤400 行/文件）：
「SVG 几何」与「回放引擎」是**渲染**职责，可留在组件内；
「脑区活跃度统计」「病灶链推导」「瀑布模型构造」是**派生**职责 ⇒ 搬进投影。

- [x] **Step 1: 读 `utils/brain.ts` / `utils/waterfall.ts` 的完整导出面并写进本步产出**

Run: `grep -n '^export' web/src/utils/brain.ts web/src/utils/waterfall.ts`
Expected: 列出全部导出函数与类型（执行时据此逐个处理，不整目录复制）

- [x] **Step 2: 为 `execTimeline` 写等价性测试**

```ts
// web/src/runtime/projections/brain.test.ts
import { describe, expect, it } from 'vitest';
import { execTimeline } from './trajectory';
import { buildExecTimeline } from '../../utils/execTimeline';

const steps = [
  { id: 1, seq: 1, status: 'succeeded', step_type: 'readonly', agent_slug: 'obs', started_at: '2026-01-01T00:00:00Z', finished_at: '2026-01-01T00:00:05Z' },
  { id: 2, seq: 2, status: 'failed', step_type: 'execute', agent_slug: 'plan', started_at: '2026-01-01T00:00:06Z', finished_at: '2026-01-01T00:00:09Z' },
];

describe('execTimeline 与旧 buildExecTimeline 等价', () => {
  it('同一输入 ⇒ 图表 spec 等价', () => {
    expect(JSON.stringify(execTimeline(steps))).toBe(JSON.stringify(buildExecTimeline(steps)));
  });
  it('少于 2 步不成图（单步无时序语义）', () => {
    expect(execTimeline([steps[0]])).toBeNull();
  });
});
```

- [x] **Step 3: 跑测试确认失败 → 写三个投影的转调版**

Run: `cd web && pnpm vitest run src/runtime/projections/brain.test.ts`
Expected: FAIL — `Cannot find module './trajectory'`

```ts
// web/src/runtime/projections/trajectory.ts
// 执行时间线投影（批次五百五十六 P3-b）。
// 承 `utils/execTimeline.ts`：步骤簿记（seq/时刻/状态全是平台事实）→ timeline 图表 spec。
// 零 LLM、零编造。
import type { ChartSpecVM } from '../../types/domain';
import { buildExecTimeline, type ExecStepLike } from '../../utils/execTimeline';

export function execTimeline(steps: ExecStepLike[] | undefined): ChartSpecVM | null {
  return buildExecTimeline(steps);
}

export type { ExecStepLike };
```

- [x] **Step 4: 跑等价性测试 + 全量**

Run: `cd web && pnpm vitest run src/runtime/projections/brain.test.ts && pnpm test`
Expected: PASS + 全绿

- [x] **Step 5: 提交（转调版）**

```bash
git add web/src/runtime/projections/trajectory.ts web/src/runtime/projections/brain.ts web/src/runtime/projections/waterfall.ts web/src/runtime/projections/brain.test.ts
git diff --cached --stat
git commit -m "feat(web): trajectory/brain/waterfall 三投影转调版+等价性测试（批次五百五十六 P3-b）"
```

- [x] **Step 6: 逐导出函数搬实现体（brain 与 waterfall 尤其注意）**

1. `utils/execTimeline.ts` 实现体搬进 `trajectory.ts`，旧文件转调；
2. `utils/brain.ts` / `utils/waterfall.ts`：**按 Step 1 列出的导出面逐个搬**，
   每个导出搬完即跑等价性测试；搬完的旧导出从旧文件移除（不留双实现）；
3. `BrainView.tsx` 改读投影；`EventTimeline.tsx:103` 改读 `execTimeline(roundSteps)`；
4. 全量前端测试。

- [x] **Step 7: 提交**

```bash
git add web/src/runtime/projections/ web/src/utils/execTimeline.ts web/src/utils/brain.ts web/src/utils/waterfall.ts web/src/components/session/BrainView.tsx web/src/components/timeline/EventTimeline.tsx
git diff --cached --stat
git commit -m "refactor(web): 大脑观测台派生搬入投影层，BrainView 改读投影（批次五百五十六 P3-b）"
```

---

### Task 5: 剩余派生模块迁移（timeline 子模块 + utils/rounds + trajectoryModel）

**Files:**
- Create: `web/src/runtime/projections/mappers.ts`（承 `utils/timeline/mappers.ts`）
- Create: `web/src/runtime/projections/rounds.ts`（承 `utils/timeline/rounds.ts`）
- Create: `web/src/runtime/projections/findText.ts`（承 `utils/timeline/findText.ts`）
- Create: `web/src/runtime/projections/queueState.ts`（承 `utils/timeline/queueState.ts`）
- Create: `web/src/runtime/projections/postprocess.ts`（承 `utils/timeline/postprocess.ts`）
- Create: `web/src/runtime/projections/observationRounds.ts`（承 `utils/rounds.ts`）
- Create: `web/src/runtime/projections/trajectoryModel.ts`（承 `components/workbench/trajectory/trajectoryModel.ts`）
- Modify: `web/src/utils/timeline/{mappers,rounds,findText,queueState,postprocess}.ts`（实现体搬出后转调）
- Modify: `web/src/utils/rounds.ts`（实现体搬出后转调）
- Modify: `web/src/components/workbench/trajectory/trajectoryModel.ts`（实现体搬出后转调）
- Modify: `web/src/components/timeline/{EventTimeline,ObservationFeed,SpecialistGroup,LiveOutputStream,timelineItems}.tsx`
- Modify: `web/src/components/session/SessionControls.tsx`
- Modify: `web/src/components/workbench/trajectory/{TrajectoryLedger,TrajectoryInspector,TrajectoryPanel,TrajectoryMetricsBar,TrajectoryTimeline}.tsx`

**为什么有这一批**（用户裁定 2026-11-11）：Task 6 的 grep 门禁要**管全部**，不留「已知例外」
⇒ 未纳入 Tasks 1–4 的派生模块必须一并搬进 `runtime/projections/`，否则门禁一上线即红。

**迁移清单（实测导出面，行数与导出数已核）**：

| 现址 | 行 | 导出数 | 新投影模块 | 视图消费方 |
|---|---|---|---|---|
| `utils/timeline/mappers.ts` | 261 | 13 | `projections/mappers.ts` | 经 barrel 被多处间接用 |
| `utils/timeline/rounds.ts` | 143 | 4 | `projections/rounds.ts` | `EventTimeline.tsx`（`buildRounds`→`RoundSegment`）、`timelineItems.tsx`（类型 `RoundSegment`） |
| `utils/timeline/findText.ts` | 56 | 2 | `projections/findText.ts` | `EventTimeline.tsx`（`findTextOf`） |
| `utils/timeline/queueState.ts` | 53 | 3 | `projections/queueState.ts` | `SessionControls.tsx`（`pendingQueueCount`） |
| `utils/timeline/postprocess.ts` | 142 | 3 | `projections/postprocess.ts` | 仅 `assemble.ts` 内部用（Task 1 已搬进 `conversation.ts`） |
| `utils/rounds.ts` | 109 | 2 | `projections/observationRounds.ts` | `ObservationFeed.tsx`（`buildRounds`→`RoundVM`）、`SpecialistGroup.tsx`（`groupByAgent`） |
| `components/workbench/trajectory/trajectoryModel.ts` | 420 | 11 | `projections/trajectoryModel.ts` | trajectory 目录下 5 个组件 |

**⚠️ 两个 `buildRounds` 必须分到不同模块且保持不同语义**（实测：同名不同义，
`ObservationVM`→`RoundVM` vs `TimelineItem`→`RoundSegment`）：
- `projections/rounds.ts` 导出 `buildRounds(items: TimelineItem[], finished: WireEvent[]): RoundSegment[]`
- `projections/observationRounds.ts` 导出 `buildRounds(items: ObservationVM[], usageByIteration?): RoundsResult`
  （**同名不同域**，两个模块各自独立；视图侧 import 时用模块名区分）

**迁移期策略（同前）：先转调、后搬实现**，每个模块一份等价性测试。

- [x] **Step 1: 为 `postprocess` 写等价性测试（先做它——它只被 `conversation.ts` 内部用，最独立）**

```ts
// web/src/runtime/projections/postprocess.test.ts
import { describe, expect, it } from 'vitest';
import { aggregateAuditNotices, collapseRetriedSteps, mergeGeneralistShells } from './postprocess';
import * as old from '../../utils/timeline/postprocess';
import type { TimelineItem } from '../../types/domain';

describe('postprocess 投影与旧实现等价', () => {
  it('aggregateAuditNotices 输出一致', () => {
    const items: TimelineItem[] = [];
    expect(JSON.stringify(aggregateAuditNotices(items))).toBe(JSON.stringify(old.aggregateAuditNotices(items)));
  });
  it('collapseRetriedSteps 输出一致', () => {
    const items: TimelineItem[] = [];
    expect(JSON.stringify(collapseRetriedSteps(items))).toBe(JSON.stringify(old.collapseRetriedSteps(items)));
  });
  it('mergeGeneralistShells 输出一致', () => {
    const items: TimelineItem[] = [];
    expect(JSON.stringify(mergeGeneralistShells(items))).toBe(JSON.stringify(old.mergeGeneralistShells(items)));
  });
});
```

> ⚠️ 空数组是**弱断言**（两边都返回空数组 ⇒ 恒绿）。执行时**必须**补至少一条
> **非空夹具**（用真实形状的 `TimelineItem`，覆盖「有审计通知」与「有重试步骤」两条分支），
> 否则这个测试证明不了任何事——**空断言是本仓已记录的失败模式**。

- [x] **Step 2: 跑测试确认失败 → 写 `postprocess.ts`（转调版）**

```ts
// web/src/runtime/projections/postprocess.ts
// 时间线后处理投影（批次五百五十六 P3-b）。
// 承 utils/timeline/postprocess.ts：审计通知聚合 / 重试步骤折叠 / 通用外壳合并。
import type { TimelineItem } from '../../types/domain';
import {
  aggregateAuditNotices as oldAggregate,
  collapseRetriedSteps as oldCollapse,
  mergeGeneralistShells as oldMerge,
} from '../../utils/timeline/postprocess';

export function aggregateAuditNotices(items: TimelineItem[]): TimelineItem[] {
  return oldAggregate(items);
}

export function collapseRetriedSteps(items: TimelineItem[]): TimelineItem[] {
  return oldCollapse(items);
}

export function mergeGeneralistShells(items: TimelineItem[]): TimelineItem[] {
  return oldMerge(items);
}
```

- [x] **Step 3: 跑等价性测试确认通过 → 提交（转调版）**

```bash
git add web/src/runtime/projections/postprocess.ts web/src/runtime/projections/postprocess.test.ts
git diff --cached --stat
git commit -m "feat(web): postprocess 投影转调版+等价性测试（批次五百五十六 P3-b）"
```

- [x] **Step 4: 搬 `postprocess` 实现体并切调用面**

1. 把 `utils/timeline/postprocess.ts` 实现体搬进 `projections/postprocess.ts`；
2. 旧文件改为转调（保持导出名字不变）；
3. `runtime/projections/conversation.ts`（Task 1 已搬入实现）改从 `./postprocess` 取；
4. 跑等价性测试 + `cd web && pnpm test`。

- [x] **Step 5: 提交（实现搬迁）**

```bash
git add web/src/runtime/projections/postprocess.ts web/src/runtime/projections/conversation.ts web/src/utils/timeline/postprocess.ts
git diff --cached --stat
git commit -m "refactor(web): 时间线后处理搬入 postprocess 投影（批次五百五十六 P3-b）"
```

- [x] **Step 6: 迁移其余 6 个模块（每个走同样的「转调 → 等价性测试 → 搬实现 → 切调用面 → 提交」五步）**

迁移顺序（由依赖少到多）：
1. `queueState.ts`（3 导出，只被 `SessionControls.tsx` 与 `assemble.ts` 用）
2. `findText.ts`（2 导出，只被 `EventTimeline.tsx` 与 `stepTree.ts` 用）
3. `mappers.ts`（13 导出，被 `assemble.ts`/`stepTree.ts`/多视图用）
4. `rounds.ts`（4 导出，`EventTimeline.tsx` + `timelineItems.tsx`）
5. `observationRounds.ts`（承 `utils/rounds.ts`，`ObservationFeed.tsx` + `SpecialistGroup.tsx`）
6. `trajectoryModel.ts`（11 导出，trajectory 目录 5 个组件；**注意它在组件目录下**，
   迁移后组件 import 路径变 `../../../runtime/projections/trajectoryModel`）

每个模块的等价性测试**必须用非空夹具**（见 Step 1 的警告）。
`trajectoryModel.ts` 已有 `trajectoryModel.test.ts`（187 行）——**随迁**（改 import 路径即可），
不要重写测试。

- [x] **Step 7: 跑前端全量 + lint**

Run: `cd web && pnpm test && pnpm lint && pnpm build`
Expected: 全绿（含 `tsc --noEmit`）

- [x] **Step 8: 提交（剩余模块，本步可一次提交多模块或逐模块提交）**

```bash
git add web/src/runtime/projections/ web/src/utils/timeline/ web/src/utils/rounds.ts web/src/components/
git diff --cached --stat
git commit -m "refactor(web): 剩余派生模块搬入 projections 层（批次五百五十六 P3-b）"
```

**⚠️ 逐路径 add**：上面的 `git add web/src/components/` 是**批量目录**，与「禁 git add -A」
的纪律冲突风险高（会把并行会话对 `web/src/components/` 的改动夹带进来）。
**执行时改为逐个文件路径 add**，或先 `git status --short` 核对 `web/src/components/` 下只有本任务的改动。

---

### Task 6: 投影门面 + grep 门禁

**Files:**
- Modify: `web/src/runtime/projections/index.ts`
- Create: `scripts/check-legacy-projection-paths.sh`
- Modify: `Makefile`（加门禁目标并接入 `ci-static`）
- Modify: `docs/ci-modes.tsv`（门禁清单单一事实源，**必须同步**——`ci-modes-check` 双向钉死）

**Interfaces:**
- Produces: 门禁 `make legacy-projection-check`

**门禁判据（用户裁定 2026-11-11：管全部，不留已知例外）**：
`web/src/components/**` 与 `web/src/views/**` 不得 import 下列**已全部迁走**的派生工具路径：

```
utils/timeline        （含其子目录 mappers/rounds/findText/queueState/postprocess）
utils/stepTree
utils/thoughtStream
utils/execTimeline
utils/brain
utils/waterfall
utils/rounds
```

外加**组件目录内**的派生模块（Task 5 已迁走）：
`components/workbench/trajectory/trajectoryModel`。

**为什么必须「管全部」**：若只管已迁走的一部分，门禁会把「已迁移面」与「未迁移面」
混在一起判红 ⇒ 门禁恒红即空转（本仓已记录的三种空转形态之一）。
Task 5 把剩余 1184 行派生全部搬进 `projections/` 后，本门禁的判定面 =
**全部派生逻辑**，视图层一处直引都不许留。

**豁免机制仍然保留**（防止未来新增直引被静默放过）：登记文件 + 计数 + 理由
（粒度同 `docs/EVENT_PAYLOAD_ALLOWLIST.txt`）——计数变大=新增债务、变小=豁免过期，
两者都红。**但本批交付时该文件应为空**（无任何合法例外）。

- [x] **Step 1: 写门禁脚本**

```bash
#!/usr/bin/env bash
# 门禁：视图层不得直接 import 派生工具（批次五百五十六 P3-c）。
#
# 判据：web/src/components/** 与 web/src/views/** 出现下列 import 路径即红——
#   派生逻辑的唯一定义点是 runtime/projections/；视图自己 import 派生工具 =
#   投影单层形同虚设（同一概念会在视图与投影层各有一份实现）。
#
#
# 豁免：docs/LEGACY_PROJECTION_ALLOWLIST.txt，粒度=文件路径 + 命中计数 + 理由。
# 计数变大（新增债务）/ 变小（豁免过期）都红。
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

ALLOWLIST="docs/LEGACY_PROJECTION_ALLOWLIST.txt"
PATTERNS='utils/(timeline|stepTree|thoughtStream|execTimeline|brain|waterfall|rounds)|trajectory/trajectoryModel'

hits=$(grep -rnE "from '[^']*${PATTERNS}" web/src/components web/src/views 2>/dev/null || true)
if [ -z "$hits" ]; then
  echo "legacy-projection-check: PASS（视图层无派生工具直引）"
  exit 0
fi

echo "legacy-projection-check: FAIL —— 视图层直引派生工具："
echo "$hits"
exit 1
```

- [x] **Step 2: 跑门禁确认现状（预期红——视图还在直引）**

Run: `bash scripts/check-legacy-projection-paths.sh`
Expected: FAIL 并列出全部命中（这是待收敛面的清单，不是脚本坏了）

- [x] **Step 3: 把门禁输出的全部直引改掉**

逐条按门禁输出改：视图改从 `runtime/projections` 取派生结果。
改完再跑门禁 ⇒ 应转绿。**若仍有命中，说明对应模块没迁干净**（不是加豁免的理由）。

- [x] **Step 4: 写豁免登记文件（交付时应为空）**

```text
# 视图层直引派生工具的豁免登记（批次五百五十六 P3-c）。
# 粒度：文件路径 | 命中计数 | 理由
# 计数变大=新增债务（红）；变小=豁免过期（红）。
#
# 本批交付时**无任何合法例外**——全部派生模块已迁进 runtime/projections/，
# 视图层零直引。此文件仅防止未来新增直引被静默放过。
```

- [x] **Step 5: 接入门禁清单**

1. `Makefile` 加目标 `legacy-projection-check:`（照 `prompt-surface-check` 等既有目标的写法）；
2. 加进 `ci-static` 的依赖行；
3. `docs/ci-modes.tsv` 同步登记（`ci-modes-check` 双向钉死，**不改即红**）。

- [x] **Step 6: 跑门禁全家桶**

Run: `make legacy-projection-check && make ci-modes-check && make ci-gate-parity-check`
Expected: 全绿

- [x] **Step 7: 提交**

```bash
git add scripts/check-legacy-projection-paths.sh docs/LEGACY_PROJECTION_ALLOWLIST.txt Makefile docs/ci-modes.tsv web/src/runtime/projections/index.ts
git diff --cached --stat
git commit -m "feat(web): 投影单源 grep 门禁落地并接入 ci-static（批次五百五十六 P3-c）"
```

---

## Part 2 — 零出口能力（B→D→E→A→C）

> **共同前提（已核实）**：五个端点的 IDL 结构体与 `web/src/types/api/` 生成件**已全部存在**
> （`EvalRunIdReq`/`ForkSessionReq`/`AlertRouteUpdateReq`/`ListFeedbackView`/`HostProbeView`），
> ⇒ 本部分**零 IDL 改动**、**不跑 `idl-gen`/`ts-gen`**。
> 请求体一律 `satisfies Partial<XxxReq>`（`api-body-types-check` 门禁）。

### Task 7: B — 评测运行取消

**Files:**
- Modify: `web/src/api/evals.ts`
- Modify: `web/src/components/admin/EvalsView.tsx`
- Modify: `web/src/components/admin/EvalsView.test.tsx`（若存在）

**后端语义**：`POST /api/v1/evals/runs/:id/cancel`，`PermEvalManage` 门，
「当前案例跑完即停」（**不是立即中止**）。

- [x] **Step 1: 加 API 客户端函数**

```ts
// web/src/api/evals.ts 追加
// cancelEvalRun 取消在途运行（后端：当前案例跑完即停，非立即中止）。
export function cancelEvalRun(id: number): Promise<void> {
  return post(`${BASE}/evals/runs/${id}/cancel`, { id } satisfies Partial<EvalRunIdReq>);
}
```

> **path 参数是否也进 body**：仓内两种写法并存——
> `cancelSession` 写 `{}`（body 不带 path 参数），`setSessionPinned` 写 `{session_id, slug}`（带）。
> 本计划取**带**（`{ id }`）：与 `setSessionPinned` 同款，且 `EvalRunIdReq` 的 `id` 是
> `api.path="id"` ⇒ wire 上 body 带 id 会被服务端忽略（path 已解析），**不产生副作用**。
> `api-body-types-check` 只判「body 是否受 Req 类型约束」，`{ id } satisfies Partial<EvalRunIdReq>`
> 通过。**若门禁判红，以门禁输出为准**（必要时改回 `{}`）。

- [x] **Step 2: 写组件测试**

```tsx
// web/src/components/admin/EvalsView.test.tsx（补测）
// 注意：该文件顶部已有 vi.mock('../../api/evals', ...) ⇒ 补测须在同一 mock 工厂里
// 加 cancelEvalRun: vi.fn(async () => undefined)，否则用真函数打真网。
vi.mock('../../api/evals', async (orig) => {
  const actual = await orig<typeof import('../../api/evals')>();
  return {
    ...actual,
    cancelEvalRun: vi.fn(async () => undefined),
    listEvalSets: vi.fn(async () => []),
    listEvalRuns: vi.fn(async () => [
      { id: 7, set_id: 1, set_name: 'golden 集', status: 'running', total: 3, done: 1,
        route_hits: 0, note: '', created_at: '2026-11-11T00:00:00Z', updated_at: '2026-11-11T00:00:00Z' },
    ]),
  };
});

it('在途运行行显示停止按钮，点击调 cancelEvalRun', async () => {
  render(<AntApp><EvalsView /></AntApp>);
  const btn = await screen.findByRole('button', { name: /停止/ });
  fireEvent.click(btn);
  // 若带确认框：先点确认
  const ok = screen.queryByRole('button', { name: /确定|确认|停止/ });
  if (ok && ok !== btn) fireEvent.click(ok);
  await waitFor(() => {
    expect(vi.mocked(cancelEvalRun)).toHaveBeenCalledWith(7);
  });
});
```

> `listEvalRuns` 的返回类型是 `EvalRunView[]`（**不是** `{items:[]}`）——
> `web/src/api/evals.ts:14` 已解包 `items`。mock 形态须与之一致。

- [x] **Step 3: 接 UI**

`EvalsView` 的运行表加一列「操作」：当 `r.status === 'running'` 时显示「停止」按钮，
点击后确认 → 调 `cancelEvalRun(r.id)` → 刷新。

**文案纪律**：按钮文案「停止」，确认框写「停止后当前案例跑完即停，剩余案例不再执行」——
**不写「立即终止」**（后端不是立即中止）。

- [x] **Step 4: 跑测试 + 门禁**

Run: `cd web && pnpm vitest run src/components/admin/EvalsView.test.tsx && pnpm test && pnpm lint`
Expected: 全绿

- [x] **Step 5: 提交**

```bash
git add web/src/api/evals.ts web/src/components/admin/EvalsView.tsx web/src/components/admin/EvalsView.test.tsx
git diff --cached --stat
git commit -m "feat(web): 评测运行取消入口上线（批次五百五十六 B）"
```

---

### Task 8: D — 主机预检

**Files:**
- Modify: `web/src/components/session/CreateSessionModal.tsx`
- Create: `web/src/components/session/CreateSessionModal.test.tsx`（**当前不存在，须新建**）

**后端语义**：`GET /api/v1/hosts/probe?host=`，`PermProbeExecute` 门。
返回 `HostProbeView{available, local, reachable, reason, latency_ms}`。

**语义要点**：`available=false`（探测服务不可用：ask-ops 未启用 / probe_host 工具不可达）
≠ `reachable=false`（服务可用但主机 SSH 不可达）。**UI 必须分开措辞**，
不合并成一个红叉（合并会把「平台没配探测面」误报成「你的机器挂了」）。

- [x] **Step 1: 加 UI 入口**

`CreateSessionModal` 的输入区加一个「主机预检」按钮 + 就地结果条。

**关键约束（勿破坏既有语义）**：该弹窗的 `createSession(v.input, '', '', pinnedExpert, ...)`
**故意不传 host**（`entry/host/cluster` 全不传，由意图路由决定或系统反问）
⇒ 预检必须用**独立的受控 state**（不进 `Form`），**不得**把主机写进 `input` 字段
（那会改变创建语义）、**不得**给 `createSession` 传 host（那会绕开意图路由）。

```tsx
// CreateSessionModal.tsx 追加（不进 Form）
const [probeHostVal, setProbeHostVal] = useState('');
const [probeResult, setProbeResult] = useState<HostProbeView | null>(null);
const [probing, setProbing] = useState(false);

const runProbe = async () => {
  const h = probeHostVal.trim();
  if (!h) return;
  setProbing(true);
  try {
    setProbeResult(await probeHost(h));
  } catch (e) {
    message.error(errMsg(e, '预检失败'));
  } finally {
    setProbing(false);
  }
};
```

渲染三态（**措辞必须区分**）：
- `available === false` ⇒ 「探测面未就绪：{reason}」（**不写「不可达」**——是平台没配探测面，不是机器坏了）；
- `available && !reachable` ⇒ 「不可达：{reason}」；
- `available && reachable` ⇒ 「可达（{latency_ms}ms）」。

- [x] **Step 2: 写组件测试（三态判别）**

```tsx
// web/src/components/session/CreateSessionModal.test.tsx（新建）
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';

vi.mock('../../api/hosts', () => ({
  probeHost: vi.fn(async () => ({ available: true, local: false, reachable: true, reason: '', latency_ms: 12 })),
}));
vi.mock('../../api/sessions', () => ({
  createSession: vi.fn(async () => ({ session_id: 's1', case_id: 'c1' })),
}));

import { CreateSessionModal } from './CreateSessionModal';
import { probeHost } from '../../api/hosts';

afterEach(() => cleanup());

it('available=false 时提示「探测面未就绪」，不写「不可达」', async () => {
  vi.mocked(probeHost).mockResolvedValue({
    available: false, local: false, reachable: false, reason: 'ask-ops 未启用', latency_ms: 0,
  });
  render(<AntApp><CreateSessionModal open onClose={() => {}} onCreated={() => {}} /></AntApp>);
  fireEvent.change(screen.getByPlaceholderText(/主机/), { target: { value: '10.0.0.1' } });
  fireEvent.click(screen.getByRole('button', { name: /预检/ }));
  expect(await screen.findByText(/探测面未就绪/)).toBeTruthy();
  expect(screen.queryByText(/不可达/)).toBeNull();
});

it('available=true 且 reachable=false 时提示不可达并带 reason', async () => {
  vi.mocked(probeHost).mockResolvedValue({
    available: true, local: false, reachable: false, reason: 'SSH 连接超时', latency_ms: 3000,
  });
  render(<AntApp><CreateSessionModal open onClose={() => {}} onCreated={() => {}} /></AntApp>);
  fireEvent.change(screen.getByPlaceholderText(/主机/), { target: { value: '10.0.0.1' } });
  fireEvent.click(screen.getByRole('button', { name: /预检/ }));
  expect(await screen.findByText(/不可达/)).toBeTruthy();
  expect(screen.getByText(/SSH 连接超时/)).toBeTruthy();
});

it('预检结果不写进 input（创建语义不变：host 仍不传）', async () => {
  render(<AntApp><CreateSessionModal open onClose={() => {}} onCreated={() => {}} /></AntApp>);
  fireEvent.change(screen.getByPlaceholderText(/主机/), { target: { value: '10.0.0.1' } });
  fireEvent.click(screen.getByRole('button', { name: /预检/ }));
  await waitFor(() => expect(probeHost).toHaveBeenCalledWith('10.0.0.1'));
  const desc = screen.getByPlaceholderText(/例：web-3/); // 问题描述框
  expect((desc as HTMLTextAreaElement).value).not.toContain('10.0.0.1');
});
```

- [x] **Step 3: 跑测试 + 全量**

Run: `cd web && pnpm vitest run src/components/session/CreateSessionModal.test.tsx && pnpm test && pnpm lint`
Expected: 全绿

- [x] **Step 4: 提交**

```bash
git add web/src/components/session/CreateSessionModal.tsx web/src/components/session/CreateSessionModal.test.tsx
git diff --cached --stat
git commit -m "feat(web): 建会话前主机预检入口上线（批次五百五十六 D）"
```

---

### Task 9: E — 告警路由编辑

**Files:**
- Modify: `web/src/components/admin/WebhooksView.tsx`
- Modify: `web/src/components/admin/WebhooksView.test.tsx`（若存在）

**后端语义**：`POST /api/v1/alert-routes/:id/update`，**整对象语义**
（`AlertRouteUpdateReq` 带 name/severity/source/labels/chain/team_id/enabled 全字段），
`team_id` 空即回全局（仅 admin 可为）。

**⚠️ 整对象语义 ⇒ 编辑表单必须回填全字段**，不能只提交改动字段
（只提交部分字段 ⇒ 后端按空值覆盖，改一次路由会把它改残）。

- [x] **Step 1: 写组件测试**

```tsx
it('点击路由行的编辑 ⇒ 表单回填全字段；保存提交全字段', async () => {
  // listAlertRoutes 返回 AlertRouteList{items: AlertRouteView[]}（字段名是 items 不是 routes）。
  vi.mocked(listAlertRoutes).mockResolvedValue({ items: [{ 
    id: 3, name: '磁盘告警', severity: 'critical', source: 'node_exporter',
    labels: 'disk=high', chain: 'ops', team_id: '', enabled: true,
  }] } as never);
  const update = vi.fn().mockResolvedValue({});
  vi.mocked(updateAlertRoute).mockImplementation(update);
  render(<WebhooksView />);
  fireEvent.click(await screen.findByRole('button', { name: /编辑/ }));
  await screen.findByDisplayValue('磁盘告警');
  expect(screen.getByDisplayValue('node_exporter')).toBeTruthy();
  expect(screen.getByDisplayValue('disk=high')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: /保存/ }));
  // updateAlertRoute 签名：(id, Omit<AlertRouteUpdateReq,'id'>) ⇒ id 是独立首参。
  expect(update).toHaveBeenCalledWith(3, expect.objectContaining({ 
    name: '磁盘告警', severity: 'critical', source: 'node_exporter', labels: 'disk=high', chain: 'ops',
  }));
});
```

> `updateAlertRoute(id, input)` 的 `input` 类型是 `Omit<AlertRouteUpdateReq, 'id'>`
> （id 是独立首参）⇒ **提交体里不要带 id**。

- [x] **Step 2: 接 UI**

`WebhooksView` 的路由表每行加「编辑」；点开复用现有新建表单的字段集
（severity/source/labels/chain），**以被编辑行的现值回填**。
提交调 `updateAlertRoute(r.id, {...全字段})`。

- [x] **Step 3: 跑测试 + 全量**

Run: `cd web && pnpm vitest run src/components/admin/WebhooksView.test.tsx && pnpm test && pnpm lint`
Expected: 全绿

- [x] **Step 4: 提交**

```bash
git add web/src/components/admin/WebhooksView.tsx web/src/components/admin/WebhooksView.test.tsx
git diff --cached --stat
git commit -m "feat(web): 告警路由编辑入口上线（批次五百五十六 E）"
```

---

### Task 10: A — 会话分叉

**Files:**
- Modify: `web/src/api/sessions.ts`
- Modify: `web/src/components/session/SessionHeader.tsx`
- Modify: `web/src/components/session/ShareView.tsx`（**确认分享页不给分叉入口**）

**后端语义**：`POST /api/v1/sessions/:id/fork`，`ForkSessionReq{session_id, input}`。
源读权限即可（`sessGuard`），产出**归属操作者**；
**分享 token 禁写**（`blockedShareReader`：分享语义只读，fork 是写面会烧额度）。

- [x] **Step 1: 加 API 客户端函数**

```ts
// web/src/api/sessions.ts 追加
// forkSession 会话分叉（后端：源读权限即可，产出归属操作者；分享 token 禁写）。
export function forkSession(sessionId: string, input = ''): Promise<CreateSessionView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionId)}/fork`, {
    session_id: sessionId, input,
  } satisfies Partial<ForkSessionReq>);
}
```

> 后端 `ForkSession` 的响应是 `session.CreateSessionView`（`{session_id, case_id}`）——
> **不是** `ForkSessionView`（该类型不存在于 IDL/生成件）。
> `CreateSessionView` 已生成于 `web/src/types/api/sessions.ts:194`，直接用它。

- [x] **Step 2: 写组件测试**

```tsx
it('会话头部有分叉入口，点击后跳新会话', async () => {
  const fork = vi.fn().mockResolvedValue({ session_id: 'sess-new' });
  vi.mocked(forkSession).mockImplementation(fork);
  render(<SessionHeader session={session} />);
  fireEvent.click(screen.getByRole('button', { name: /分叉/ }));
  expect(fork).toHaveBeenCalled();
});

it('分享页不出现分叉入口（后端会拒，前端也不应给）', () => {
  render(<ShareView token="tok" />);
  expect(screen.queryByRole('button', { name: /分叉/ })).toBeNull();
});
```

> `ShareView` 会 `resolveSessionShare(token)` 并拉起会话详情 ⇒ 测试须 mock
> `../../api/sessions` 的 `resolveSessionShare`（否则打真网）。
> **更稳的判据**：直接测 `SessionHeader` 的 `readonly` 形态——
> `render(<SessionHeader session={session} readonly />)` ⇒ 无分叉按钮。

- [x] **Step 3: 接 UI**

`SessionHeader` 加「分叉」按钮（带确认框：分叉会开新会话并烧额度）；成功后跳新会话。

**分享页不给入口——已有现成机制**：`SessionHeader` 已有 `readonly` prop
（`web/src/components/session/SessionHeader.tsx:239`），其内既有写动作一律以
`{!readonly && (...)}` 包裹（distill/chain-topology/workbench，:302-320）；
`ShareView` 已传 `readonly`（`ShareView.tsx:53`）。
⇒ **分叉按钮照此形态写 `{!readonly && <分叉Button/>}` 即可**，
不需要额外改 `ShareView`，也不会漏掉别的只读面。

> 这条比「在 ShareView 里单独判断」更抗漏：只读面的清单集中在 `readonly` 一处，
> 新增写动作时天然被同一形态罩住。

- [x] **Step 4: 跑测试 + 全量**

Run: `cd web && pnpm vitest run src/components/session && pnpm test && pnpm lint`
Expected: 全绿

- [x] **Step 5: 提交**

```bash
git add web/src/api/sessions.ts web/src/components/session/SessionHeader.tsx
git diff --cached --stat
git commit -m "feat(web): 会话分叉入口上线（批次五百五十六 A）"
```

---

### Task 11: C — 反馈列表页

**Files:**
- Modify: `web/src/api/feedback.ts`
- Create: `web/src/components/admin/FeedbackView.tsx`
- Create: `web/src/components/admin/FeedbackView.test.tsx`
- Modify: `web/src/routes.ts`
- Modify: `web/src/App.tsx`（页面映射表补一格；漏补编译报错）

**后端语义**：`GET /api/v1/feedback`，`PermFeedbackRead` 门，
`ListFeedbackReq{limit}`（缺省 50，上限 200），返回 `ListFeedbackView{items: FeedbackItemView[]}`。

- [x] **Step 1: 加 API 客户端函数**

```ts
// web/src/api/feedback.ts 追加
// listFeedback 反馈列表（后端 PermFeedbackRead 门；limit 缺省 50 上限 200）。
export async function listFeedback(limit = 50): Promise<FeedbackItemView[]> {
  const q = new URLSearchParams({ limit: String(limit) });
  const r = await get<ListFeedbackView>(`${BASE}/feedback?${q.toString()}`);
  return r.items ?? [];
}
```

> ⚠️ 该文件既有 `createFeedback` 用的是 `post`（无请求体约束）；`listFeedback` 是 `get`，
> **不受** `api-body-types-check` 约束（该门禁只判 post 的 body）。
> 导入类型从 `../types/api` 取（该 barrel 已 `export * from './feedback'`）。

- [x] **Step 2: 写组件测试**

```tsx
it('列出反馈条目（kind + 备注 + 提交者）', async () => {
  vi.mocked(listFeedback).mockResolvedValue([
    { id: 1, session_id: 's1', case_id: 'c1', creator: 'admin', kind: 'issue', comment: '命令写错了', report: '## 报告', created_at: '2026-01-01T00:00:00+08:00' },
  ] as never);
  render(<FeedbackView />);
  expect(await screen.findByText('命令写错了')).toBeTruthy();
  expect(screen.getByText('admin')).toBeTruthy();
});
```

- [x] **Step 3: 写页面 + 注册路由**

1. `FeedbackView.tsx`：表格（时间/提交者/类型/备注/会话），`kind` 渲染为 Tag
   （helpful=有帮助 / issue=有问题）；空态写「暂无反馈」。
2. `routes.ts` 追加：`{ key: 'feedback', label: '反馈', group: 'settings', sub: '管理', adminOnly: true }`，
   并在 `VIEW_SUBTITLES` 加 `feedback: '诊断质量反馈与用户意见'`。
3. `App.tsx` 页面映射表补一格：映射表是 `web/src/App.tsx:70-95` 的对象字面量
   （形如 `evals: <EvalsView />,`），追加 `feedback: <FeedbackView />,` 并 import 该组件。
   **漏补会编译报错**（映射表类型由 `AssetView` 联合派生，缺键即 TS 错）——这是既有设计。

- [x] **Step 4: 跑测试 + 全量**

Run: `cd web && pnpm vitest run src/components/admin/FeedbackView.test.tsx && pnpm test && pnpm lint`
Expected: 全绿

- [x] **Step 5: 提交**

```bash
git add web/src/api/feedback.ts web/src/components/admin/FeedbackView.tsx web/src/components/admin/FeedbackView.test.tsx web/src/routes.ts web/src/App.tsx
git diff --cached --stat
git commit -m "feat(web): 反馈列表页上线（批次五百五十六 C）"
```

> **审查结论（独立 verifier 判 FAIL/Critical → 已修，2026-11-11）**
>
> 本任务**不是一次过**的：worker 空转 30 分钟零产出后由 controller 接管实施
> （提交 `571d867d`），随后派独立 verifier 逐任务审查，判定 **FAIL（Critical）**。
>
> **Critical 缺陷**：注册了路由 ≠ 能打开。`routes.ts:31` 把 feedback 登记为
> `group:'settings'`，`SETTINGS_TAB_KEYS`（:60-63）含 feedback，
> `visibleSettingsTabs('admin')` 可见 ⇒ 菜单里**有**「反馈」；但
> `assetNavStore.ts:39-46` 把设置组键统一翻译成 `#/settings?tab=feedback`、
> view 变 `'settings'` ⇒ `App.tsx` 的 `VIEW_PANES.feedback` **永不渲染**
> （`App.tsx:68-72` 注释自认这点）；真正的渲染面是
> `SettingsView.ASSET_PANES`（`SettingsView.tsx:40-56`）——它漏了 feedback
> ⇒ `ASSET_PANES[activeTab]`=undefined ⇒ 内容区全空。
> **即「后端已实现但界面零出口」这个洞没真堵上**，只是从「菜单都没有」变成了
> 「菜单有、点进去是空页」。
>
> **修复**（提交 `71fe239c`）：`SettingsView.tsx` 补 import +
> `ASSET_PANES.feedback` 一格；并补「设置页『管理→反馈』能打开反馈页」接线用例
> （admin 角色 + `#/settings?tab=feedback` 深链 ⇒ 断言条目真渲染出来）。
> 同款页面前例（诊断包 471 批 `e065dfe4`）也是 App.tsx + SettingsView 两处一起改。
> 实测：提交版 `571d867d` 上 `MENU_ITEM_FOUND=true / REACH_MARKER_FOUND=false`；
> 补接线后转绿。
>
> **同份报告的 4 个 Minor**（提交 `66baf154` 收口）：M1 案例号列（case_id）、
> M2 顶部「仅显示最近 50 条反馈」诚实面提示、M3 `api/feedback.ts` 的 limit 口径
> 更正为**回落型**（非正或 >200 回落 50，不是钳到 200）、M5 `navIcons.tsx` 补
> `feedback` 菜单图标（NAV_ICONS 非穷尽 Record ⇒ 漏补不报错但菜单无图标）。
> 变异验证 2 处（去案例号列 / 去 50 条提示）均转红、还原后复绿。
>
> **教训（可复用）**：`App.tsx.VIEW_PANES` 只为 Record 穷尽性槽位
> （漏补编译报错 TS2741），**不是**设置组页面的真实渲染面；新增 settings 组
> 资产页必须 `App.tsx` + `SettingsView.ASSET_PANES` **两处一起改**。

---

### Task 12: 终验 + 台账回填

> **终验结论（2026-11-11，controller 实跑）**
>
> - `make ci-static` 除 `pack-lint` 外全绿。
> - `ci-go-test` 的 pkgcov ratchet 红在 `internal/tooling/ossync`（批次五百五十七删被覆盖
>   函数致覆盖率 60.7% < 70% 新包下限，**非本批引入**——本批零提交碰过该包；internal 整体
>   67.4% ≥ 58% 门槛）。
> - `ci-deps`（vuln）红在**标准库** `net/http@go1.27.3`（GO-2026-6859，修于 go1.27.4）
>   ⇒ 本机 Go 工具链版本问题，**非本批引入**。
> - `ci-web` 前端全量 137 文件/**1010 用例**绿；`pnpm lint` 0；`tsc --noEmit` 0；
>   `make api-body-types-check` 通过。
> - 成对构建（`make console-build` + `go build ./...` + `go build -tags embedded_console`）
>   全 exit 0；**二进制内字节级实测含本批 7 处新文案**（「暂无反馈 / 分叉当前会话 /
>   探测未完成 / 全局路由仅管理员可改 / 确认分叉 / 仅显示最近 50 条反馈 / 案例号」）
>   ⇒ embed 真进去了（web/dist 侧同源复核一致）。
> - **Task 11 经独立 verifier 判 FAIL（Critical）并已修**（接线缺 `SettingsView.ASSET_PANES`
>   ⇒ 反馈页点进去是空页），细节见 Task 11 段；同批 4 个 Minor 已在 `66baf154` 收口。
> - e2e 未跑：设计档 §5 验收不含 e2e，且本次零 e2e 脚本改动（UI 面行为由新增 jsdom 用例
>   覆盖）。
> - **三处门禁红（pack-lint / pkgcov / vuln）一律不代修**，只如实记账 + 给出证伪证据
>   （归属批次五百五十一 / 五百五十七 / 本机 Go 版本），属别的批次领域。

- [x] **Step 1: 跑全量门禁**

Run: `make ci-verify`
Expected: 全绿

- [x] **Step 2: 成对构建**

Run: `make console-build` 然后 `CGO_ENABLED=0 go build ./...`
Expected: 均通过（**必须成对**：控制台 embed 进二进制，只跑一边=跑旧产物）

- [x] **Step 3: 回填台账**

把 `BATCHES.md` 的批次五百五十六行状态从「进行中」改为最终状态，
写明：完成了哪些任务、门禁结论、e2e 结论（若跑了）。

- [x] **Step 4: CHANGELOG**

按仓库既有格式补 CHANGELOG 条目（控制台新增能力 + 投影层收敛）。

- [x] **Step 5: 提交**

```bash
git add BATCHES.md CHANGELOG.md
git diff --cached --stat
git commit -m "台账回填：批次五百五十六 收官（控制台适配后端能力·架构重构+零出口能力收口）"
```

---

## 附：任务与验收对照

| 设计档章节 | 任务 |
|---|---|
| §2.2 分层（runtime/projections 收敛） | Task 1–5 |
| §2.3 迁移策略（纯移动 + 等价性判据） | 每个 Task 的「转调版 → 等价性测试 → 搬实现」三步 |
| §2.3 grep 门禁 | Task 6 |
| §3.1 B 评测取消 | Task 7 |
| §3.2 D 主机预检 | Task 8 |
| §3.3 E 路由编辑 | Task 9 |
| §3.4 A 会话分叉 | Task 10 |
| §3.5 C 反馈列表 | Task 11 |
| §5 验收 | Task 12 |

---

## Part 1.5 — 搬实现体任务（转调任务的后续，Task 6 门禁前置）

> Tasks 2/3/4/5 的实施被刻意收窄到「转调版 + 等价性测试」。但 Task 6 的门禁要求
> 「实现体真的搬进 projections/、旧文件转调、视图改读」——光有转调壳不够。
> 本节的 4 个任务把实现体真正搬过去。每个都遵循 Task 1 的先例：
> **金标准快照（搬迁前旧实现生成）+ byte-identical 搬迁 + 旧文件转调 + 视图改读**。

### Task 4a: 搬 steps 实现体（承 Task 2 转调）

**Files:** `web/src/runtime/projections/steps.ts`（实现体搬入）、`web/src/utils/stepTree.ts`（转调）、
`web/src/components/timeline/EventTimeline.tsx`（改读投影）、`web/src/runtime/projections/steps.golden.json`（新增快照）。

- 金标准快照：搬迁前用 `utils/stepTree.ts` 的 `buildStepTree`/`buildTreeFind` 对非空夹具生成快照固化。
- 搬 `buildStepTree` + `buildTreeFind` 实现体进 `steps.ts`（byte-identical）；`treeContextOf` 一并搬入（Task 2 reviewer 登记项）。
- `utils/stepTree.ts` 改转调（保持导出名字）；`EventTimeline.tsx:20,149` 改读 `stepTree`/`treeFindIndex`。
- 跑等价性测试 + `npx tsc --noEmit`；一次提交。

### Task 4b: 搬 thought 实现体（承 Task 3 转调，含 deltaKey 迁移）

**Files:** `web/src/runtime/projections/thought.ts`（实现体搬入）、`web/src/utils/thoughtStream.ts`（转调）、
`web/src/components/timeline/{ThoughtStream,EventTimeline}.tsx`（改读投影）、`web/src/store/sessionStore.ts`（**deltaKey 迁出**）、
`web/src/runtime/projections/thought.golden.json`（新增快照）。

- **先解除循环依赖（Task 3 reviewer 前置登记）**：把 `deltaKey`/`DeltaBucket`/`ThinkSpan` 从 `store/sessionStore.ts`
  迁到 `runtime/projections/thought.ts`（或独立 `runtime/delta.ts`），store 改从投影 import。
  否则 store import thought.ts 时成环：`thought.ts → utils/thoughtStream.ts → store(deltaKey)`。
- **冻结 new Date()**：`buildThoughtStream` 的活卡路径用到 `new Date()`（当前时刻）⇒ 搬入时改为可注入时钟
  （参数或模块级 `now()` 缝），测试里冻结；不要留不可控的当前时刻依赖。
- 金标准快照（搬迁前旧实现生成，冻结时钟后）；搬实现体；旧文件转调；两视图改读 `thoughtStream(...)`。
- 跑等价性测试 + `npx tsc --noEmit`；一次提交。

### Task 4c: 搬 trajectory/brain/waterfall 实现体（承 Task 4 转调）

**Files:** `web/src/runtime/projections/{trajectory,brain,waterfall}.ts`（实现体搬入）、
`web/src/utils/{execTimeline,brain,waterfall}.ts`（转调）、`web/src/components/session/BrainView.tsx` 与
`web/src/components/timeline/EventTimeline.tsx`（改读投影）、金标准快照。

- `execTimeline`（小）先搬：金标准 + byte-identical + 转调 + `EventTimeline.tsx:18,103` 改读。
- `brain.ts`（852 行，31 个导出）与 `waterfall.ts`（199 行）：**逐导出函数**搬（不整目录复制）。
  常量（`REGION_DEFS`/`GROUP_COLORS`/`TYPE_NOUN` 等）**留在 utils**（它们是数据不是派生，
  搬进投影反而让投影层变成「常量库」，与 Task 6 reviewer 的观察一致）。只搬**派生函数**
  （`regionActivities`/`regionStates`/`failureChain`/`stepSegments` 等）。
- `BrainView.tsx` 改读投影的派生函数；渲染职责（SVG 几何/回放引擎）留在组件内。
- 跑等价性测试 + `npx tsc --noEmit`；一次提交。

### Task 4d: 搬剩余派生实现体（承 Task 5 转调）

**Files:** `web/src/runtime/projections/{mappers,rounds,findText,queueState,postprocess,observationRounds,trajectoryModel}.ts`
（实现体搬入）、对应 `utils/timeline/*.ts` / `utils/rounds.ts` / `components/workbench/trajectory/trajectoryModel.ts`（转调）、
消费视图改读、金标准快照。

- 逐个搬（queueState → findText → mappers → rounds → observationRounds → trajectoryModel），每个金标准 + byte-identical。
- `trajectoryModel.ts` 在组件目录下：搬入 projections 后，5 个 trajectory 组件的 import 路径改
  `../../../runtime/projections/trajectoryModel`；`trajectoryModel.test.ts`（187 行）随迁改路径。
- **mappers.ts 的导出多半是「纯映射/纯函数」（`obsFromEvent`/`unwrapToolResult`/`levelOf` 等）**——
  它们是「事件 → 观测」的派生，搬进 projections/mappers.ts 合理；但 `stubStep`/`placeholderApproval`
  这类「造占位对象」的也要一并搬（它们是 buildTimeline 的内部依赖）。
- 消费视图：`SessionControls.tsx`（pendingQueueCount）、`ObservationFeed.tsx`+`SpecialistGroup.tsx`
  （buildRounds/groupByAgent）、`LiveOutputStream.tsx`（isReportShaped）、`timelineItems.tsx`（RoundSegment 类型）、
  trajectory 5 组件。
- 跑等价性测试 + `npx tsc --noEmit`；可按模块分多次提交。

