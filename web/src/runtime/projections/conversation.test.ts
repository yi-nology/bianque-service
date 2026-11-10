// conversation 投影（批次五百五十六 P3-b）：等价性判据。
//
// 为什么不是「新旧实现对比」而是「金标准快照」：实现体搬进本目录后，旧文件
// `utils/timeline/assemble.ts` 已删 ⇒ 「旧实现」不再存在，逐条对比无从谈起。
// 判据改为**冻结输出快照**：快照由**搬迁前**的旧实现生成（见下方 git 溯源注释），
// 任何输出差异都判红——这就是「行为等价」在搬迁后的可执行形态。
//
// ⚠️ 快照来源：`conversation.golden.json` 由搬迁前的 `buildTimeline`（旧
// `utils/timeline/assemble.ts`）对同一输入生成，一次性固化。改本文件实现 ⇒ 快照
// 必须人工复核后更新（差异即回归，不得静默刷新）。
import { describe, expect, it } from 'vitest';
import { conversationItems } from './conversation';
import golden from './conversation.golden.json';
import type { ApprovalView, SessionView, StepView } from '../../types/api';
import type { WireEvent } from '../../types/domain';

const session = {
  session_id: 's1',
  case_id: 'c1',
  status: 'running',
} as unknown as SessionView;

const step = (id: number, over: Partial<StepView> = {}): StepView =>
  ({
    id,
    agent_slug: 'specialists/diag',
    step_type: 'diagnose',
    status: 'running',
    error: '',
    report: '',
    parent_step_id: 0,
    seq: id,
    depth: 1,
    started_at: '',
    finished_at: '',
    ...over,
  }) as unknown as StepView;

const ev = (id: number, type: string, over: Partial<WireEvent> = {}): WireEvent =>
  ({
    id,
    type,
    level: 'info',
    session_id: 's1',
    occurred_at: `2026-01-01T00:00:${String(id).padStart(2, '0')}`,
    ...over,
  }) as WireEvent;

// 与 conversation.golden.json 同源的一组输入（覆盖会话起点/用户气泡/意图卡/
// 步骤卡/观测归附/用量汇总/审批占位卡七类条目）。
const steps = [step(1)];
const events = [
  ev(1, 'session_created', { payload: { entry: 'trouble', host: 'h1' } }),
  ev(2, 'user_input', { payload: { text: '查一下磁盘' } }),
  ev(3, 'intent_routed', {
    payload: { target: 'specialists/diag', priority: 'p1', source: 's', reason: 'r' },
  }),
  ev(4, 'step_started', { step_id: 1, payload: { agent: 'specialists/diag', label: '巡检' } }),
  ev(5, 'reasoning', { step_id: 1, payload: { agent: 'a', text: '思考', iteration: 1 } }),
  ev(6, 'tool_call', {
    step_id: 1,
    payload: { agent: 'a', tool: 'ls', args: '{}', iteration: 1 },
  }),
  ev(7, 'tool_result', { step_id: 1, payload: { agent: 'a', tool: 'ls', result: 'out' } }),
  ev(8, 'llm_usage', {
    step_id: 1,
    payload: { prompt_tokens: 10, completion_tokens: 5, cost_usd: 0.01 },
  }),
  ev(9, 'step_finished', { step_id: 1, payload: { status: 'succeeded' } }),
  ev(10, 'approval_requested', {
    payload: { approval_id: 'ap1', request_type: 'exec', risk_level: 2 },
  }),
];
const approvals = {} as Record<string, ApprovalView>;

describe('conversationItems 输出等价（对照搬迁前金标准）', () => {
  it('同一输入 ⇒ 与搬迁前快照逐条等价', () => {
    const items = conversationItems({ session, steps, events, approvals, report: null });
    expect(items).toEqual(golden);
  });

  it('session 为 null ⇒ 空数组', () => {
    const neu = conversationItems({
      session: null,
      steps: [],
      events: [ev(1, 'text', { payload: { text: 'x' } })],
      approvals: {},
      report: null,
    });
    expect(neu).toEqual([]);
  });
});
