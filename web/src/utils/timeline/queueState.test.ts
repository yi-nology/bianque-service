// 排队态派生单测（批三百）：徽标真值 pendingQueueCount 与气泡态 queueStateOf 同源——
// 未排队/排队中/已续跑/已移除/已取消作废/接管六态+多条混合计数。
import { describe, expect, it } from 'vitest';
import { pendingQueueCount, queueStateOf } from '../../runtime/projections/queueState';
import type { WireEvent } from '../../types/domain';

function ev(id: number, type: string, payload: Record<string, unknown> = {}): WireEvent {
  return { id, type, session_id: 's1', occurred_at: '2026-10-01T10:00:00Z', payload } as unknown as WireEvent;
}

describe('queueStateOf', () => {
  const sorted = (list: WireEvent[]) => [...list].sort((a, b) => a.id - b.id);

  it('普通输入（非排队）全假', () => {
    const s = queueStateOf(ev(1, 'user_input', { text: '你好' }), sorted([ev(1, 'user_input', { text: '你好' })]));
    expect(s).toMatchObject({ queued: false, consumed: false, removed: false, dropped: false });
  });

  it('排队中（其后无结算事件）', () => {
    const e = ev(5, 'user_input', { text: '排队里', queued: true });
    const s = queueStateOf(e, sorted([e, ev(9, 'tool_call')]));
    expect(s).toMatchObject({ queued: true, consumed: false, removed: false, dropped: false });
  });

  it('其后 session_created=已续跑', () => {
    const e = ev(5, 'user_input', { text: '排队里', queued: true });
    const s = queueStateOf(e, sorted([e, ev(8, 'session_created')]));
    expect(s.consumed).toBe(true);
  });

  it('queue_removed 前缀关联=已移除（前 80 字预览）', () => {
    const e = ev(5, 'user_input', { text: '一条比较长的排队输入内容', queued: true });
    const s = queueStateOf(e, sorted([e, ev(8, 'queue_removed', { text: '一条比较长的排队输入' })]));
    expect(s.removed).toBe(true);
  });

  it('取消终局（非 steered）随取消作废；steered 不作废', () => {
    const e = ev(5, 'user_input', { text: 'q', queued: true });
    expect(queueStateOf(e, sorted([e, ev(8, 'session_finished', { status: 'cancelled' })])).dropped).toBe(true);
    expect(queueStateOf(e, sorted([e, ev(8, 'session_finished', { status: 'cancelled', steered: true })])).dropped).toBe(false);
    expect(queueStateOf(e, sorted([e, ev(8, 'queue_abandoned')])).dropped).toBe(true);
  });
});

describe('pendingQueueCount 徽标真值', () => {
  it('零（无排队）/混合态只数真在排的', () => {
    expect(pendingQueueCount([ev(1, 'user_input', { text: 'a' }), ev(2, 'tool_call')])).toBe(0);
    const q1 = ev(5, 'user_input', { text: '在排 1', queued: true });
    const q2 = ev(6, 'user_input', { text: '在排 2', queued: true });
    const done = ev(7, 'user_input', { text: '已续跑', queued: true });
    const count = pendingQueueCount([
      q1,
      q2,
      done,
      ev(10, 'session_created'), // 只结算 q1/q2 之后的？——session_created 在全部三条之后
    ]);
    // 三条 queued 都在 session_created(10) 之前→全部 consumed？不：consumed 判据是
    // 「其后有 session_created」——q1/q2/done 的 id 都 <10，皆 consumed，真值 0
    expect(count).toBe(0);
    // 追加一条更晚的排队输入（在 session_created 之后）仍真在排
    const later = ev(12, 'user_input', { text: '新的排队', queued: true });
    expect(pendingQueueCount([q1, done, ev(10, 'session_created'), later])).toBe(1);
  });
});
