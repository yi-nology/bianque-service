// 故障时间线瀑布模型测试（批次二百三十一）：时间窗→lane/旗标/审批 span/密度带、
// 点击时刻→cutoff 反查、刻度与时长格式。夹具同 brain.test.ts 的 ev 形态（UTC 整秒，
// 勿用 10:00:60Z——RFC3339 秒 60 非法 Date.parse=NaN，二百二十二教训在案）。
import { describe, expect, it } from 'vitest';
import {
  buildWaterfall,
  cutoffForTimeMs,
  fmtDur,
  timeTicks,
  utcHMS,
  WF_DENSITY_BUCKETS,
  WF_LANES_MAX,
} from '../runtime/projections/waterfall';
import type { WireEvent } from '../types/domain';

function ev(id: number, type: string, opts: { payload?: Record<string, unknown>; level?: string; at?: string; step?: number } = {}): WireEvent {
  return {
    id,
    type,
    level: opts.level ?? 'info',
    session_id: 's',
    step_id: opts.step,
    payload: opts.payload ?? {},
    occurred_at: opts.at ?? '2026-10-05T10:00:00Z',
  } as unknown as WireEvent;
}

const at = (s: string) => `2026-10-05T${s}Z`;

describe('waterfall buildWaterfall', () => {
  it('窗空/全窗无有效时戳→null', () => {
    expect(buildWaterfall([], 0, [])).toBeNull();
    expect(buildWaterfall([ev(1, 'tool_call', { at: '不是时间' })], 1, [])).toBeNull();
  });

  it('lane=step_id 首尾时戳+计数+slug/status 回填；按 startMs 升序', () => {
    const events = [
      ev(1, 'user_input', { at: at('10:00:00') }),
      ev(2, 'tool_call', { at: at('10:00:10'), step: 2 }),
      ev(3, 'tool_result', { at: at('10:00:40'), step: 2 }),
      ev(4, 'reasoning', { at: at('10:00:50'), step: 1 }),
      ev(5, 'step_finished', { at: at('10:01:20'), step: 1 }),
    ];
    const steps = [
      { id: 1, agent_slug: 'platform/fault-diagnosis', status: 'succeeded' },
      { id: 2, agent_slug: 'platform/k8s', status: 'failed' },
    ];
    const m = buildWaterfall(events, events.length, steps)!;
    expect(m.t0).toBe(Date.parse(at('10:00:00')));
    expect(m.t1).toBe(Date.parse(at('10:01:20')));
    // user_input 无 step_id 不成 lane；step 2 在 10:00:10 先于 step 1 的 10:01:00
    expect(m.lanes.map((l) => l.stepId)).toEqual([2, 1]);
    const l2 = m.lanes[0];
    expect(l2.slug).toBe('platform/k8s');
    expect(l2.status).toBe('failed');
    expect(l2.count).toBe(2);
    expect(l2.endMs - l2.startMs).toBe(30_000);
  });

  it('旗标=末轮链节（chainHit 单源+轮次边界+与红线同集），话术走 CHAIN_LABELS、未收录回落类型字面', () => {
    const events = [
      ev(1, 'user_input', { at: at('10:00:00') }),
      ev(2, 'tool_result', { payload: { tool: 'sshx' }, level: 'error', at: at('10:00:20'), step: 1 }),
      ev(3, 'future_unknown_event', { level: 'error', at: at('10:00:30'), step: 1 }),
      ev(4, 'session_cancel_requested', { level: 'error', at: at('10:00:35'), step: 1 }),
      ev(5, 'session_finished', { payload: { error: 'boom' }, at: at('10:00:40') }),
    ];
    const m = buildWaterfall(events, events.length, [{ id: 1, agent_slug: 'a/b', status: 'failed' }])!;
    // 3 号无解剖位=不进旗标（与脑图红线同集，两处计数必须一致）
    expect(m.marks.map((x) => x.label)).toEqual(['工具报错', 'session_cancel_requested', '会话终止']);
    expect(m.marks[0].stepId).toBe(1);
    expect(m.lanes[0].anomaly).toBe(true); // 链节落 step 1 → 行尾红旗
    // 新一轮锚点后的旧轮链节不再入图（跨轮串线=因果假线）
    const m2 = buildWaterfall([...events, ev(6, 'user_input', { at: at('10:01:00') })], 7, [])!;
    expect(m2.marks).toHaveLength(0);
  });

  it('审批 span=endMs=start+wait；零等待不成条；pending 计数透传', () => {
    const events = [
      ev(1, 'approval_requested', { payload: { approval_id: 'A', risk_level: 'high' }, at: at('10:00:00') }),
      ev(2, 'approval_decided', { payload: { approval_id: 'A' }, at: at('10:00:50') }),
      ev(3, 'approval_requested', { payload: { approval_id: 'B' }, at: at('10:00:05') }),
      ev(4, 'approval_decided', { payload: { approval_id: 'B' }, at: at('10:00:05') }),
    ];
    const m = buildWaterfall(events, events.length, [])!;
    expect(m.approvals).toHaveLength(1); // 零等待的 B 不成假条
    const a = m.approvals[0];
    expect(a.waitMs).toBe(50_000);
    expect(a.endMs).toBe(Date.parse(at('10:00:50')));
    expect(a.riskLevel).toBe('high');
    expect(m.pendingApprovals).toBe(0);
  });

  it('密度带=桶数固定、值域 [0,1]、峰值归一 1', () => {
    const events = Array.from({ length: 12 }, (_, i) => ev(i + 1, 'tool_call', { at: at(`10:00:${String(i).padStart(2, '0')}`) }));
    const m = buildWaterfall(events, events.length, [])!;
    expect(m.density).toHaveLength(WF_DENSITY_BUCKETS);
    expect(Math.max(...m.density)).toBeCloseTo(1);
    for (const d of m.density) expect(d).toBeGreaterThanOrEqual(0);
    // 同刻双事件落同桶：该桶归一=1，其余=0
    const twin = buildWaterfall([ev(1, 'tool_call', { at: at('10:00:00') }), ev(2, 'tool_call', { at: at('10:00:00') })], 2, [])!;
    expect(twin.density.filter((d) => d > 0)).toEqual([1]);
  });

  it('lane 截断 WF_LANES_MAX，lanesTotal 报全量', () => {
    const steps = Array.from({ length: WF_LANES_MAX + 5 }, (_, i) => ({ id: i + 1, agent_slug: `s/${i}`, status: 'succeeded' }));
    const events = steps.map((s, i) => ev(i + 1, 'step_started', { at: at(`10:${String(Math.floor(i / 60)).padStart(2, '0')}:${String(i % 60).padStart(2, '0')}`), step: s.id }));
    const m = buildWaterfall(events, events.length, steps)!;
    expect(m.lanes.length).toBe(WF_LANES_MAX);
    expect(m.lanesTotal).toBe(WF_LANES_MAX + 5);
  });
});

describe('waterfall 点击反查与刻度', () => {
  it('cutoffForTimeMs：=该时刻起第一个带时戳事件序号；超窗尾=全量；坏时戳跳过', () => {
    const events = [
      ev(1, 'tool_call', { at: at('10:00:10') }),
      ev(2, 'tool_call', { at: '坏' }),
      ev(3, 'tool_call', { at: at('10:00:30') }),
    ];
    expect(cutoffForTimeMs(events, Date.parse(at('10:00:00')))).toBe(1);
    expect(cutoffForTimeMs(events, Date.parse(at('10:00:20')))).toBe(3);
    expect(cutoffForTimeMs(events, Date.parse(at('10:01:00')))).toBe(3);
  });

  it('timeTicks：单调、落窗内、≤7 根；零时长=[t0]', () => {
    const t0 = Date.parse(at('10:00:07'));
    const ticks = timeTicks(t0, t0 + 200_000);
    expect(ticks.length).toBeLessThanOrEqual(7);
    for (let i = 1; i < ticks.length; i++) expect(ticks[i]).toBeGreaterThan(ticks[i - 1]);
    expect(ticks[0]).toBeGreaterThanOrEqual(t0);
    for (const v of ticks) expect(v).toBeLessThanOrEqual(t0 + 200_000);
    expect(timeTicks(t0, t0)).toEqual([t0]);
  });

  it('fmtDur/utcHMS 形态：59s / 1min0s / 1h1m / HH:MM:SS', () => {
    expect(fmtDur(59_000)).toBe('59s');
    expect(fmtDur(60_000)).toBe('1min0s');
    expect(fmtDur(3_661_000)).toBe('1h1m');
    expect(fmtDur(-5)).toBe('0s');
    expect(utcHMS(Date.parse(at('10:05:09')))).toBe('10:05:09');
  });
});
