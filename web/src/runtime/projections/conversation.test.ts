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
