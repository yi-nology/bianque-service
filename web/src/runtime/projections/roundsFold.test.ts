// planRoundRows（批次六百一十九）：折叠可见性判定的唯一决策点。
// 判据：折叠只吞过程步骤，历史轮结论卡（round-report）必须外露（否则「第二次对话
// 一开始第一次结论就消失」从折叠路径回归）；「收起本轮」只在展开态出现。
import { describe, expect, it } from 'vitest';
import { planRoundRows, type RoundSegment } from './rounds';
import type { TimelineItem } from '../../types/domain';

const group = (over: Partial<RoundSegment>): RoundSegment => ({
  kind: 'group', key: 'g1', count: 2, collapsible: true, status: 'succeeded', ...over,
});

const userMsg: TimelineItem = {
  kind: 'user-msg', text: '问题', queued: false, consumed: false, takeover: false,
  dropped: false, removed: false, ev: { id: 1 } as never,
};
const step: TimelineItem = { kind: 'step', node: { step: { id: 1 } } as never };
const roundReport: TimelineItem = { kind: 'round-report', stepId: 1, raw: '结论' };

const collapsed: RoundSegment = group({ items: [step, roundReport] });

describe('planRoundRows 折叠外露（批次六百一十九）', () => {
  it('折叠组：摘要行 + 结论卡外露，过程步骤收进摘要、无「收起本轮」', () => {
    const rows = planRoundRows([collapsed], () => false);
    expect(rows.map((r) => r.kind)).toEqual(['summary', 'row']);
    const visible = rows.flatMap((r) => (r.kind === 'row' ? [r.item.kind] : []));
    expect(visible).toEqual(['round-report']);
  });

  it('展开组：过程步骤与结论卡都在 + 收尾行', () => {
    const rows = planRoundRows([collapsed], () => true);
    expect(rows.map((r) => r.kind)).toEqual(['row', 'row', 'collapse']);
    const visible = rows.flatMap((r) => (r.kind === 'row' ? [r.item.kind] : []));
    expect(visible).toEqual(['step', 'round-report']);
  });

  it('不可折叠组（live/含待审批）恒展开：无摘要行、无收尾行', () => {
    const rows = planRoundRows([group({ items: [step, roundReport], collapsible: false, status: 'live' })], () => false);
    expect(rows.map((r) => r.kind)).toEqual(['row', 'row']);
  });

  it('异常轮（failed）即使 collapsible 也恒展开', () => {
    const rows = planRoundRows([group({ items: [step, roundReport], status: 'failed' })], () => false);
    expect(rows.map((r) => r.kind)).toEqual(['row', 'row', 'collapse']);
  });

  it('独立条目与折叠组混排：用户气泡/报告行照常外露，折叠组只外露结论', () => {
    const segs: RoundSegment[] = [
      { kind: 'item', item: userMsg, key: 'e1', count: 1, collapsible: false },
      collapsed,
      { kind: 'item', item: roundReport, key: 'e2', count: 1, collapsible: false },
    ];
    const rows = planRoundRows(segs, () => false);
    const kinds = rows.map((r) => (r.kind === 'item' || r.kind === 'row' ? r.item.kind : r.kind));
    expect(kinds).toEqual(['user-msg', 'summary', 'round-report', 'round-report']);
  });
});