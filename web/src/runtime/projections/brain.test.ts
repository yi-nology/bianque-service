// 投影回归门（批次五百五十六 P3-b；批次 592 删除纯转发壳后的形态）：
// trajectory/brain/waterfall 三投影的**金标准快照 + 非平凡具体值**判据。
//
// 历史：本文件最早写于「转调版」阶段，那时 utils/brain、utils/waterfall 是独立实现，
// 逐个等价 sweep 有判据力。全量搬迁后两处 utils 壳只剩 re-export，sweep 退化为自比；
// 批次 592 直接删除壳与本处等价 sweep，回归重量留在：
//   · brain.golden.json（4c-2a 批 15 函数，搬迁前旧实现固化的快照，逐字等价断言）；
//   · utils/brain.test.ts 等（已改为直调投影层的直接值断言）；
//   · 本文件非平凡具体值断言（regionActivities/regionStates/failureChain 等）。
// 夹具覆盖：brain 的
// regionOf/unmapped/regionActivities/regionStates/failureChain/stepSegments/approvalWaits；
// waterfall 的 buildWaterfall/刻度工具——全部用真实 WireEvent 夹具断言具体输出值。
import { describe, expect, it } from 'vitest';
import * as brainProj from './brain';
import golden from './brain.golden.json';
import * as wfProj from './waterfall';
import type { WireEvent } from '../../types/domain';

// ── brain/waterfall 共用事件窗：一个真实的失败轮次（工具报错→审批提请未决→环节
// 收口失败→会话失败收尾）。末轮锚=session_created(0)，基底节有未决审批（waiting 判据）。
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

describe('brain 投影派生函数（非平凡具体值）', () => {
  it('regionOf/unmappedEvents 非平凡：映射命中 + 未分区事件显形', () => {
    expect(brainProj.regionOf('tool_call')?.key).toBe('cerebellum');
    expect(brainProj.regionOf('memory_recalled')?.key).toBe('hippocampus'); // 前缀通路
    expect(brainProj.regionOf('totally_unknown_type')).toBeNull();
    const withUnknown = [...events, { id: 8, type: 'future_event_xyz', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:21Z', payload: {} }] as unknown as WireEvent[];
    const unmapped = brainProj.unmappedEvents(withUnknown, withUnknown.length);
    expect(unmapped.length).toBe(1);
    expect(unmapped[0].type).toBe('future_event_xyz');
    expect(brainProj.unmappedEvents(events, cutoff).length).toBe(0); // 夹具窗本身全映射
  });

  it('regionActivities 非平凡：分区计数/sqrt 归一/最近条/末次下标', () => {
    const acts = brainProj.regionActivities(events, cutoff);
    expect(acts.length).toBe(9); // REGION_DEFS 九区恒在（解剖位不随热度消失）
    const cereb = acts.find((a) => a.region.key === 'cerebellum')!;
    expect(cereb.count).toBe(2); // tool_call + tool_result
    expect(cereb.magnitude).toBe(1); // max=2，sqrt(2/2)
    expect(cereb.lastIndex).toBe(2);
    expect(cereb.recent.length).toBe(2);
    const lang = acts.find((a) => a.region.key === 'language')!;
    expect(lang.count).toBe(2); // reasoning + step_finished
    const thal = acts.find((a) => a.region.key === 'thalamus')!;
    expect(thal.count).toBe(0);
    expect(thal.magnitude).toBe(0);
    expect(thal.lastIndex).toBe(-1);
  });

  it('regionStates 非平凡：环节失败落前额叶红 + 审批未决基底节琥珀 + 呼吸尾', () => {
    const states = brainProj.regionStates(events, cutoff);
    expect(states.prefrontal.status).toBe('error'); // step_finished failed → 调度责任
    expect(states.cerebellum.status).toBe('error'); // tool_result 是 error 级
    expect(states.basal.status).toBe('waiting'); // 提请 1 > 裁决 0
    expect(states.language.status).toBe('normal');
    expect(states.language.breathing).toBe(true); // 窗尾 3 条内有 reasoning/step_finished
    expect(states.cerebellum.breathing).toBe(false);
  });

  it('failureChain 非平凡：链节/话术/narrative/首尾下标全钉具体值', () => {
    const chain = brainProj.failureChain(events, cutoff);
    expect(chain).not.toBeNull();
    expect(chain!.hops.length).toBe(3);
    expect(chain!.regions).toEqual(['cerebellum', 'language', 'prefrontal']);
    expect(chain!.narrative).toBe('小脑·工具报错 → 语言区·环节收口失败 → 前额叶·会话终止');
    expect(chain!.firstIndex).toBe(2); // tool_result
    expect(chain!.lastIndex).toBe(6); // session_finished
    expect(chain!.hops[0].label).toBe('工具报错');
    // warn 级的 approval_requested 不在 CHAIN_WARN_TYPES，不进链
    expect(chain!.hops.some((h) => h.type === 'approval_requested')).toBe(false);
  });

  it('stepSegments 非平凡：按窗内首现序、slug/status 取自 StepMeta、首尾下标正确', () => {
    const segs = brainProj.stepSegments(events, cutoff, stepMetas);
    expect(segs).toEqual([
      { stepId: 1, slug: 'obs', status: 'succeeded', startIndex: 1, endIndex: 2 },
      { stepId: 2, slug: 'act', status: 'failed', startIndex: 3, endIndex: 5 },
    ]);
  });

  it('approvalWaits 非平凡：未决单按窗尾封顶（终态会话不拿现实时钟夸大）', () => {
    const sum = brainProj.approvalWaits(events, cutoff, Date.now());
    expect(sum.pendingCount).toBe(1);
    expect(sum.waits.length).toBe(1);
    expect(sum.waits[0].pending).toBe(true);
    expect(sum.waits[0].waitMs).toBe(10000); // 00:00:10 → 窗尾收尾 00:00:20
    expect(sum.pendingMaxMs).toBe(10000);
  });

  it('toolLatencyTop/metabolismByAgent 非平凡：工具时延按合计降序入账', () => {
    const toolEvents = [
      { id: 1, type: 'tool_call', level: 'info', session_id: 's', step_id: 1, occurred_at: '2026-01-01T00:00:01Z', payload: { tool: 'run_shell', agent: 'act' } },
      { id: 2, type: 'tool_result', level: 'info', session_id: 's', step_id: 1, occurred_at: '2026-01-01T00:00:03Z', payload: { tool: 'run_shell', latency_ms: 1200 } },
      { id: 3, type: 'llm_usage', level: 'info', session_id: 's', step_id: 1, occurred_at: '2026-01-01T00:00:04Z', payload: { agent: 'act', model: 'm1', prompt_tokens: 100, completion_tokens: 50, duration_ms: 800 } },
    ] as unknown as WireEvent[];
    const top = brainProj.toolLatencyTop(toolEvents, toolEvents.length);
    expect(top.length).toBe(1);
    expect(top[0].tool).toBe('run_shell');
    const metab = brainProj.metabolismByAgent(toolEvents, toolEvents.length);
    expect(metab.length).toBe(1);
    expect(metab[0].agent).toBe('act');
  });
});

describe('waterfall 投影（非平凡具体值）', () => {
  it('buildWaterfall 非平凡：轴/章回/旗标/审批 span/密度带全钉具体值', () => {
    const t0 = Date.parse('2026-01-01T00:00:00Z');
    const t1 = Date.parse('2026-01-01T00:00:20Z');
    const m = wfProj.buildWaterfall(events, cutoff, stepMetas);
    expect(m).not.toBeNull();
    expect(m!.t0).toBe(t0);
    expect(m!.t1).toBe(t1);
    expect(m!.spanMs).toBe(20000);
    expect(m!.lanes.length).toBe(2);
    expect(m!.lanesTotal).toBe(2);
    expect(m!.lanes[0]).toMatchObject({ stepId: 1, slug: 'obs', status: 'succeeded', anomaly: true });
    expect(m!.lanes[1]).toMatchObject({ stepId: 2, slug: 'act', status: 'failed', anomaly: true });
    expect(m!.lanes[0].count).toBe(2); // step1 带时戳事件数
    expect(m!.lanes[1].count).toBe(3);
    expect(m!.marks.map((k) => k.label)).toEqual(['工具报错', '环节收口失败', '会话终止']);
    expect(m!.marks[2].stepId).toBeNull(); // session_finished 无 step_id
    expect(m!.approvals.length).toBe(1);
    expect(m!.approvals[0]).toMatchObject({ waitMs: 10000, pending: true, riskLevel: 'high' });
    expect(m!.pendingApprovals).toBe(1);
    expect(m!.density.length).toBe(60); // WF_DENSITY_BUCKETS 桶数
    expect(m!.density.reduce((s, v) => s + v, 0)).toBeGreaterThan(0);
  });
  it('buildWaterfall 空窗/全时戳缺失 ⇒ null', () => {
    expect(wfProj.buildWaterfall([], 0, stepMetas)).toBeNull();
    const noTime = [{ id: 1, type: 'text', level: 'info', session_id: 's', occurred_at: 'not-a-time', payload: {} }] as unknown as WireEvent[];
    expect(wfProj.buildWaterfall(noTime, 1, stepMetas)).toBeNull();
  });
  it('刻度工具非平凡：cutoffForTimeMs/fmtDur/utcHMS/timeTicks', () => {
    const t0 = Date.parse('2026-01-01T00:00:00Z');
    expect(wfProj.cutoffForTimeMs(events, Date.parse('2026-01-01T00:00:03Z'))).toBe(3); // 首个 ≥ 该时刻的事件序号
    expect(wfProj.cutoffForTimeMs(events, Date.parse('2026-01-02T00:00:00Z'))).toBe(events.length); // 超窗尾=全量
    for (const ms of [0, 59000, 60000, 65000, 3661000, -5, NaN]) {
      expect(wfProj.fmtDur(ms)).toBeTypeOf('string');
    }
    expect(wfProj.fmtDur(59000)).toBe('59s');
    expect(wfProj.fmtDur(60000)).toBe('1min0s');
    expect(wfProj.fmtDur(3661000)).toBe('1h1m');
    expect(wfProj.utcHMS(t0)).toBe('00:00:00');
    const ticks = wfProj.timeTicks(t0, t0 + 20000); // span 20s → 首个 span/s≤6 的档位 5000
    expect(ticks.length).toBe(5); // t0, +5s, +10s, +15s, +20s（整窗 ≤6 根）
    expect(ticks[1] - ticks[0]).toBe(5000);
    expect(ticks[4]).toBe(t0 + 20000);
  });
});

// ── brain 第一批搬迁金标准（批次五百五十六 P3-b task-4c2a）────────────────────
// 判据 = brain.golden.json：搬迁前旧实现 utils/brain.ts 对下方同款夹具（brainEvents，
// 由一次性生成器在搬迁前写出）固化的输出快照。任何输出差异都判红——改实现或夹具
// 必须人工复核后更新快照（差异即回归，不得静默刷新）。
// 夹具含 session_finished 终态收尾且本批函数零 Date.now() 依赖，快照跨时间重跑稳定。
describe('brain 第一批搬迁金标准（task-4c2a：region 活动/状态面 + 工具/事件卡面 15 函数）', () => {
  const bev = (id: number, type: string, level: string, at: string, payload: Record<string, unknown> = {}, step_id?: number): WireEvent =>
    ({ id, type, level, session_id: 's', occurred_at: at, payload, ...(step_id !== undefined ? { step_id } : {}) }) as unknown as WireEvent;
  const bt = (s: number) => `2026-01-01T00:00:${String(s).padStart(2, '0')}Z`;
  // 与快照生成器逐字同款：正常轮 + 工具报错 + 审批配对 + 环节失败 + 代谢 + 未分区 + 成功收尾
  const brainEvents = [
    bev(1, 'session_created', 'info', bt(0)),
    bev(2, 'user_input', 'info', bt(1), { text: '帮我排查' }),
    bev(3, 'intent_routed', 'info', bt(2), { target: 'k8s-diag' }),
    bev(4, 'tool_call', 'info', bt(3), { tool: 'get_logs' }, 1),
    bev(5, 'tool_result', 'error', bt(5), { tool: 'get_logs', latency_ms: 1200, error: 'boom' }, 1),
    bev(6, 'memory_recalled', 'info', bt(6), { preview: '患者档案…' }),
    bev(7, 'reasoning', 'info', bt(7), { text: '让我想想' }, 2),
    bev(8, 'text', 'info', bt(8), { text: '初步判断…' }),
    bev(9, 'approval_requested', 'warn', bt(10), { approval_id: 'a1', risk_level: 'high' }, 2),
    bev(10, 'approval_decided', 'info', bt(40), { approval_id: 'a1' }),
    bev(11, 'step_finished', 'info', bt(41), { status: 'failed' }, 2),
    bev(12, 'tool_result', 'info', bt(42), { tool: 'k8s_analyze', latency_ms: 5000 }),
    bev(13, 'llm_usage', 'info', bt(43), { agent: 'ask-ops', model: 'glm-4.6', prompt_tokens: 1000, completion_tokens: 100, cached_tokens: 200, reasoning_tokens: 50, duration_ms: 800, cost_usd: 0.01 }),
    bev(14, 'future_unknown_event', 'info', bt(44)),
    bev(15, 'session_finished', 'info', bt(45), { status: 'succeeded' }),
  ] as WireEvent[];
  const brainCutoff = brainEvents.length;
  const g = golden as unknown as Record<string, unknown>;
  const same = (label: string, actual: unknown) =>
    expect(JSON.stringify(actual), label).toBe(JSON.stringify(g[label]));

  it('15 个被搬函数输出 ⇔ 搬迁前快照逐字等价（键序/undefined 也不漂移）', () => {
    const cerebellum = brainProj.regionEvents(brainEvents, brainCutoff, 'cerebellum');
    same('regionOf', {
      verdict_judged: brainProj.regionOf('verdict_judged')?.key ?? null,
      memory_atom_created: brainProj.regionOf('memory_atom_created')?.key ?? null,
      future_unknown_event: brainProj.regionOf('future_unknown_event')?.key ?? null,
    });
    same('pathwayStates', brainProj.pathwayStates(brainEvents, brainCutoff));
    same('projectionActive', brainProj.projectionActive(brainEvents, brainCutoff));
    same('regionActivities', brainProj.regionActivities(brainEvents, brainCutoff));
    same('regionStates', brainProj.regionStates(brainEvents, brainCutoff));
    same('unmappedEvents', brainProj.unmappedEvents(brainEvents, brainCutoff));
    same('eventIsAnomaly', brainEvents.map((e) => brainProj.eventIsAnomaly(e)));
    same('regionEvents', cerebellum);
    same('regionStats', brainProj.regionStats(cerebellum));
    same('regionDistribution', brainProj.regionDistribution(brainEvents));
    same('eventCardText', brainEvents.map((e) => brainProj.eventCardText(e)));
    same('expandableText', brainEvents.map((e) => brainProj.expandableText(e)));
    same('regionShortLabel', { cerebellum: brainProj.regionShortLabel('cerebellum'), nope: brainProj.regionShortLabel('nope') });
    same('metabolismByAgent', brainProj.metabolismByAgent(brainEvents, brainCutoff));
    same('toolLatencyTop', brainProj.toolLatencyTop(brainEvents, brainCutoff, 2));
    same('truncated', {
      regionActivities5: brainProj.regionActivities(brainEvents, 5),
      unmappedEvents5: brainProj.unmappedEvents(brainEvents, 5),
      projectionActive5: brainProj.projectionActive(brainEvents, 5),
    });
  });

  it('快照确实非平凡：钉住具体值（计数/状态/排序/文本），非空断言不假绿', () => {
    expect(g.regionOf).toEqual({ verdict_judged: 'orbitofrontal', memory_atom_created: 'hippocampus', future_unknown_event: null });
    expect(g.projectionActive).toBe(true);
    const truncated = g.truncated as { projectionActive5: boolean; unmappedEvents5: unknown[] };
    expect(truncated.projectionActive5).toBe(true); // cutoff=5 窗内已有 intent_routed（第 3 条）
    expect(truncated.unmappedEvents5).toHaveLength(0); // 未分区事件在第 14 条，截断点外
    expect(g.unmappedEvents).toHaveLength(1);
    expect(g.regionShortLabel).toEqual({ cerebellum: '小脑', nope: 'nope' });
    const acts = g.regionActivities as unknown as { region: { key: string }; count: number; magnitude: number }[];
    expect(acts).toHaveLength(9); // 解剖位恒在
    expect(acts.find((a) => a.region.key === 'cerebellum')!.count).toBe(3);
    expect(acts.find((a) => a.region.key === 'cerebellum')!.magnitude).toBeCloseTo(Math.sqrt(3 / 4)); // 最忙区=语言区(4 条)
    expect(acts.find((a) => a.region.key === 'language')!.magnitude).toBe(1);
    const states = g.regionStates as Record<string, { status: string; breathing: boolean }>;
    expect(states.cerebellum.status).toBe('error'); // tool_result error 级
    expect(states.prefrontal.status).toBe('error'); // step_finished failed → 调度责任亮前额叶
    expect(states.basal.status).toBe('normal'); // a1 已裁决，提请= settled
    expect(states.cerebellum.breathing).toBe(false); // 小脑最后活动在第 12 条（窗尾第 4），超出 3 条呼吸带
    expect(states.language.breathing).toBe(true); // 窗尾 3 条内的 llm_usage（第 13 条）
    expect(states.prefrontal.breathing).toBe(true); // session_finished（第 15 条=窗尾）
    const stats = g.regionStats as { count: number; errors: number; latencySum: number; latencyCount: number };
    expect(stats.count).toBe(3);
    expect(stats.errors).toBe(1);
    expect(stats.latencySum).toBe(6200); // 1200 + 5000
    expect(stats.latencyCount).toBe(2);
    const meta = g.metabolismByAgent as { agent: string; calls: number; prompt: number; completion: number; durationMs: number }[];
    expect(meta).toHaveLength(1);
    expect(meta[0]).toMatchObject({ agent: 'ask-ops', model: 'glm-4.6', calls: 1, prompt: 1000, completion: 100, durationMs: 800 });
    const lat = g.toolLatencyTop as { tool: string; count: number; totalMs: number; maxMs: number }[];
    expect(lat.map((r) => r.tool)).toEqual(['k8s_analyze', 'get_logs']); // 合计时延降序 top2
    expect(lat[0]).toMatchObject({ count: 1, totalMs: 5000, maxMs: 5000 });
    expect(lat[1]).toMatchObject({ count: 1, totalMs: 1200 });
    const dist = g.regionDistribution as number[];
    expect(dist.reduce((a, b) => a + b, 0)).toBe(14); // 15 事件 - 1 未分区
    const texts = g.eventCardText as string[];
    expect(texts[4]).toContain('tool_result — get_logs');
    expect(texts[14]).toContain('session_finished — succeeded');
    const expand = g.expandableText as (string | null)[];
    expect(expand[6]).toBe('让我想想'); // reasoning payload.text
    expect(expand[0]).toBeNull(); // session_created 不可展开
  });
});
