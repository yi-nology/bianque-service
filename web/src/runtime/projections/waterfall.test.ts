// 金标准等价性测试（批次五百五十六 P3-b task-4c1）：钉住「waterfall 投影派生函数搬迁
// ⇔ 搬迁前行为」。判据 = waterfall.golden.json（搬迁前旧实现 utils/waterfall.ts 对下方
// 夹具固化的输出快照）；任何输出差异都判红。
// ⚠️ 改本文件实现或夹具 ⇒ 快照必须人工复核后更新（差异即回归，不得静默刷新）。
// 夹具含 session_finished 终态收尾 ⇒ approvalWaits 按窗尾封顶，无 Date.now() 泄漏，
// 快照跨时间重跑稳定。
import { describe, expect, it } from 'vitest';
import { buildWaterfall, cutoffForTimeMs, fmtDur, timeTicks, utcHMS } from './waterfall';
import golden from './waterfall.golden.json';
import type { WireEvent } from '../../types/domain';

// 真实失败轮次：工具报错 → 审批提请未决 → 环节收口失败 → 会话失败收尾。
const events = [
  { id: 1, type: 'session_created', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:00Z', payload: {} },
  { id: 2, type: 'tool_call', level: 'info', session_id: 's', step_id: 1, occurred_at: '2026-01-01T00:00:01Z', payload: { tool: 'run_shell' } },
  { id: 3, type: 'tool_result', level: 'error', session_id: 's', step_id: 1, occurred_at: '2026-01-01T00:00:03Z', payload: { tool: 'run_shell', latency_ms: 1200, error: 'boom' } },
  { id: 4, type: 'approval_requested', level: 'warn', session_id: 's', step_id: 2, occurred_at: '2026-01-01T00:00:10Z', payload: { approval_id: 'ap1', risk_level: 'high' } },
  { id: 5, type: 'reasoning', level: 'info', session_id: 's', step_id: 2, occurred_at: '2026-01-01T00:00:12Z', payload: { text: 'hmm' } },
  { id: 6, type: 'step_finished', level: 'info', session_id: 's', step_id: 2, occurred_at: '2026-01-01T00:00:15Z', payload: { status: 'failed' } },
  { id: 7, type: 'session_finished', level: 'error', session_id: 's', occurred_at: '2026-01-01T00:00:20Z', payload: { error: '会话失败' } },
] as unknown as WireEvent[];
const cutoff = events.length;
const stepMetas = [
  { id: 1, agent_slug: 'obs', status: 'succeeded' },
  { id: 2, agent_slug: 'act', status: 'failed' },
];

describe('buildWaterfall 输出等价（对照搬迁前金标准）', () => {
  it('同一输入 ⇒ 与搬迁前快照逐字等价', () => {
    const m = buildWaterfall(events, cutoff, stepMetas);
    expect(m).toEqual(golden.model);
    expect(JSON.stringify(m)).toBe(JSON.stringify(golden.model)); // 键序/undefined 也不漂移
  });
  it('输出确实非平凡：轴/章回/旗标/审批 span/密度带全钉具体值', () => {
    const m = buildWaterfall(events, cutoff, stepMetas);
    expect(m).not.toBeNull();
    expect(m!.t0).toBe(Date.parse('2026-01-01T00:00:00Z'));
    expect(m!.spanMs).toBe(20000);
    expect(m!.lanes.map((l) => l.slug)).toEqual(['obs', 'act']); // startMs 升序
    expect(m!.lanes[0]).toMatchObject({ count: 2, anomaly: true });
    expect(m!.marks.map((k) => k.label)).toEqual(['工具报错', '环节收口失败', '会话终止']);
    expect(m!.approvals[0]).toMatchObject({ waitMs: 10000, pending: true, riskLevel: 'high' });
    expect(m!.pendingApprovals).toBe(1);
    expect(m!.density).toHaveLength(60); // WF_DENSITY_BUCKETS 桶数
    expect(m!.density.reduce((s, v) => s + v, 0)).toBeGreaterThan(0);
  });
  it('空窗/全时戳缺失 ⇒ null（边界，非主断言）', () => {
    expect(buildWaterfall([], 0, stepMetas)).toBeNull();
    const noTime = [{ id: 1, type: 'text', level: 'info', session_id: 's', occurred_at: 'not-a-time', payload: {} }] as unknown as WireEvent[];
    expect(buildWaterfall(noTime, 1, stepMetas)).toBeNull();
  });
});

describe('刻度工具输出等价（对照搬迁前金标准）', () => {
  it('cutoffForTimeMs/fmtDur/utcHMS/timeTicks 全等价且非平凡', () => {
    expect(cutoffForTimeMs(events, Date.parse('2026-01-01T00:00:03Z'))).toBe(golden.cutoffAt3s);
    expect(cutoffForTimeMs(events, Date.parse('2026-01-02T00:00:00Z'))).toBe(golden.cutoffBeyond);
    expect(golden.cutoffAt3s).toBe(3); // 首个 ≥ 该时刻的事件序号
    expect(golden.cutoffBeyond).toBe(events.length); // 超窗尾=全量
    expect([0, 59000, 60000, 3661000].map(fmtDur)).toEqual(golden.fmtDur);
    expect(fmtDur(60000)).toBe('1min0s');
    expect(utcHMS(Date.parse('2026-01-01T00:00:00Z'))).toBe(golden.utcHMS);
    expect(golden.utcHMS).toBe('00:00:00');
    expect(timeTicks(Date.parse('2026-01-01T00:00:00Z'), Date.parse('2026-01-01T00:00:20Z'))).toEqual(golden.ticks);
    expect(golden.ticks.length).toBe(5); // span 20s → 5000ms 档，整窗 ≤6 根
  });
});
