// lastTurnBoundaryAt（批次六百一十九）：历史轮结论「已被后续对话取代」的判定基准。
// 结论时刻（round-report.at）< 本值 ⇒ 它之后又开始过新回合。
// **按时间不按渲染序**：快照 fallback 步骤追加在事件条目之后会让渲染序失真。
import { describe, expect, it } from 'vitest';
import { lastTurnBoundaryAt, type RoundSegment } from './rounds';
import type { TimelineItem } from '../../types/domain';

const seg = (over: Partial<RoundSegment>): RoundSegment => ({
  kind: 'group', key: 'k', count: 1, collapsible: false, ...over,
});

const userMsgAt = (at: string, id = 1): TimelineItem => ({
  kind: 'user-msg', text: '问题', queued: false, consumed: false, takeover: false,
  dropped: false, removed: false, ev: { id, occurred_at: at } as never,
});
const sessionStartAt = (at: string, id = 1): TimelineItem => ({
  kind: 'session-start', entry: 'incident', host: 'localhost', ev: { id, occurred_at: at } as never,
});
const step: TimelineItem = { kind: 'step', node: { step: { id: 1 } } as never };
const reportAt = (at: string): TimelineItem => ({ kind: 'round-report', stepId: 1, raw: '结论', at });

const ms = (s: string) => Date.parse(s);

describe('lastTurnBoundaryAt', () => {
  it('两轮：取第二轮用户输入时刻（第一轮结论之后又开始了新回合）', () => {
    const segs: RoundSegment[] = [
      seg({ kind: 'item', item: userMsgAt('2026-11-20T07:40:00Z', 1) }),
      seg({ items: [step, reportAt('2026-11-20T07:41:00Z')] }),
      seg({ kind: 'item', item: userMsgAt('2026-11-20T07:46:00Z', 2) }),
      seg({ items: [step] }),
    ];
    const boundary = lastTurnBoundaryAt(segs);
    expect(boundary).toBe('2026-11-20T07:46:00Z');
    // 第一轮结论早于边界 ⇒ 已废弃
    expect(ms('2026-11-20T07:41:00Z') < ms(boundary)).toBe(true);
  });

  it('只有一轮：边界=本轮用户输入，结论不被判废弃', () => {
    const segs: RoundSegment[] = [
      seg({ kind: 'item', item: userMsgAt('2026-11-20T07:40:00Z') }),
      seg({ items: [step, reportAt('2026-11-20T07:43:00Z')] }),
    ];
    const boundary = lastTurnBoundaryAt(segs);
    expect(boundary).toBe('2026-11-20T07:40:00Z');
    expect(ms('2026-11-20T07:43:00Z') < ms(boundary)).toBe(false);
  });

  it('同一轮的终态报告不是新回合起点：报告到达不把本轮结论判废弃（CDP 实弹回归）', () => {
    const report: TimelineItem = { kind: 'report', markdown: '# 本轮终报' };
    const segs: RoundSegment[] = [
      seg({ kind: 'item', item: userMsgAt('2026-11-20T07:40:00Z') }),
      seg({ items: [step, reportAt('2026-11-20T07:43:00Z')] }),
      seg({ kind: 'item', item: report }),
    ];
    // 若把 report 计入边界，本轮结论会在终报到达瞬间被误标废弃
    expect(lastTurnBoundaryAt(segs)).toBe('2026-11-20T07:40:00Z');
  });

  it('渲染序失真不影响判定：fallback 步骤/旧结论排在用户输入之后仍按时间判', () => {
    // 实弹形态：会话恢复后 store 只收到新事件，旧的步骤/结论由快照 fallback 追加在尾部，
    // 渲染序变成「新用户输入 → 旧结论」——按序号判永远不触发，按时间才判得出。
    const segs: RoundSegment[] = [
      seg({ kind: 'item', item: userMsgAt('2026-11-20T07:54:00Z', 9) }),
      seg({ items: [step, reportAt('2026-11-20T07:43:00Z')] }),
    ];
    const boundary = lastTurnBoundaryAt(segs);
    expect(boundary).toBe('2026-11-20T07:54:00Z');
    expect(ms('2026-11-20T07:43:00Z') < ms(boundary)).toBe(true);
  });

  it('续跑起点（session-start）同样算新回合', () => {
    const segs: RoundSegment[] = [
      seg({ kind: 'item', item: userMsgAt('2026-11-20T07:40:00Z') }),
      seg({ items: [step, reportAt('2026-11-20T07:41:00Z')] }),
      seg({ kind: 'item', item: sessionStartAt('2026-11-20T07:50:00Z', 2) }),
    ];
    expect(lastTurnBoundaryAt(segs)).toBe('2026-11-20T07:50:00Z');
  });

  it('空 / 纯系统事件 / 缺时间戳：空串', () => {
    expect(lastTurnBoundaryAt([])).toBe('');
    expect(lastTurnBoundaryAt([seg({ items: [step, reportAt('2026-11-20T07:41:00Z')] })])).toBe('');
    const noTime: TimelineItem = {
      kind: 'user-msg', text: 'x', queued: false, consumed: false, takeover: false,
      dropped: false, removed: false, ev: { id: 1 } as never,
    };
    expect(lastTurnBoundaryAt([seg({ kind: 'item', item: noTime })])).toBe('');
  });
});