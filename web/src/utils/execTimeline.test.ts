// buildExecTimeline 确定性派生：门槛/排序/状态映射/时长字面/子步骤前缀/上限截断。
import { describe, expect, it } from 'vitest';
import { execTimeline as buildExecTimeline, fmtDur, type ExecStepLike } from '../runtime/projections/trajectory';
import type { ChartSpecVM } from '../types/domain';

const asTimeline = (s: ChartSpecVM | null) => s as Extract<ChartSpecVM, { kind: 'timeline' }>;

const step = (over: Partial<ExecStepLike> = {}): ExecStepLike => ({
  id: 1,
  agent_slug: 'ask-ops',
  step_type: 'readonly',
  status: 'succeeded',
  seq: 1,
  depth: 0,
  started_at: '2026-10-09T14:00:00+08:00',
  finished_at: '2026-10-09T14:00:12+08:00',
  ...over,
});

describe('fmtDur', () => {
  it('秒/分/时三档字面', () => {
    expect(fmtDur(59_000)).toBe('59s');
    expect(fmtDur(184_000)).toBe('3m04s');
    expect(fmtDur(3_720_000)).toBe('1h02m');
    expect(fmtDur(-1)).toBe('');
    expect(fmtDur(NaN)).toBe('');
  });
});

describe('buildExecTimeline', () => {
  it('不足 2 步不成图（快问快答零噪声）', () => {
    expect(buildExecTimeline(undefined)).toBeNull();
    expect(buildExecTimeline([])).toBeNull();
    expect(buildExecTimeline([step()])).toBeNull();
  });

  it('两步成功：标题/状态/时长/时刻字面', () => {
    const tl = asTimeline(buildExecTimeline([step(), step({ id: 2, seq: 2, agent_slug: 'log-analysis', step_type: 'execute' })]));
    expect(tl.kind).toBe('timeline');
    expect(tl.title).toBe('执行时间线');
    expect(tl.events).toHaveLength(2);
    expect(tl.events[0]).toEqual({ time: '14:00', label: 'ask-ops', status: 'ok', desc: '只读采集 · 耗时 12s' });
    expect(tl.events[1].label).toBe('log-analysis');
    expect(tl.events[1].desc).toContain('执行');
  });

  it('按 seq 排序（入参乱序不影响）', () => {
    const tl = asTimeline(buildExecTimeline([step({ id: 9, seq: 3, agent_slug: 'c' }), step({ id: 5, seq: 1, agent_slug: 'a' }), step({ id: 7, seq: 2, agent_slug: 'b' })]));
    expect(tl.events.map((e) => e.label)).toEqual(['a', 'b', 'c']);
  });

  it('状态映射：失败族 down、等待/中断 warn、过程态不断言', () => {
    const tl = asTimeline(
      buildExecTimeline([
        step({ status: 'failed', error: 'ssh: connect timeout' }),
        step({ id: 2, seq: 2, status: 'waiting_approval' }),
        step({ id: 3, seq: 3, status: 'interrupted' }),
        step({ id: 4, seq: 4, status: 'running' }),
      ]),
    );
    expect(tl.events[0].status).toBe('down');
    expect(tl.events[0].desc).toContain('ssh: connect timeout');
    expect(tl.events[1].status).toBe('warn');
    expect(tl.events[2].status).toBe('warn');
    expect(tl.events[3].status).toBeUndefined();
  });

  it('子步骤前缀、slug 缺失回退、时刻缺失留空', () => {
    const tl = asTimeline(
      buildExecTimeline([step({ depth: 1, agent_slug: 'spawn-helper' }), step({ id: 2, seq: 2, agent_slug: '', started_at: null, finished_at: null })]),
    );
    expect(tl.events[0].label).toBe('└ spawn-helper');
    expect(tl.events[1].label).toBe('步骤 2');
    expect(tl.events[1].time).toBeUndefined();
    expect(tl.events[1].desc).not.toContain('耗时');
  });

  it('未收录 step_type 回落字面不硬造', () => {
    const tl = asTimeline(buildExecTimeline([step({ step_type: 'custom_kind' }), step({ id: 2, seq: 2 })]));
    expect(tl.events[0].desc).toContain('custom_kind');
  });

  it('事件数上限 24 截断', () => {
    const many = Array.from({ length: 30 }, (_, i) => step({ id: i + 1, seq: i + 1 }));
    const tl = asTimeline(buildExecTimeline(many));
    expect(tl.events).toHaveLength(24);
  });
});
