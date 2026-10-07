// 「诊断大脑」纯逻辑面测试（批次一百三十五一期；一百五十二二期扩；二百二十盲区显形）：
// 事件→脑区映射、活跃度归一、回放截断、丘脑投射线、事件卡文本 + 二期的状态环判定、
// 通路族谱流量、聚合统计、基线样本桶（localStorage→jsdom 环境）+ 二百二十的
// execution_*/chain_parallel 补映射、未分区事件、异常判定。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import {
  baselineDelta,
  baselineMeanFor,
  eventCardText,
  eventIsAnomaly,
  pathwayStates,
  projectionActive,
  recordSample,
  regionActivities,
  regionDistribution,
  regionEvents,
  regionOf,
  regionStates,
  regionStats,
  REGION_DEFS,
  unmappedEvents,
} from './brain';
import type { WireEvent } from '../types/domain';

function ev(id: number, type: string, extra?: Record<string, unknown>, level = 'info'): WireEvent {
  return {
    id, type, level, session_id: 's', payload: extra ?? {},
    occurred_at: '2026-10-05T10:00:00Z',
  } as unknown as WireEvent;
}

function filler(n: number, startId: number): WireEvent[] {
  // 词表外类型占位事件（不落任何脑区，但占窗内下标）——二百二十起 chain_parallel 已
  // 补映射进前额叶，占位改用真正词表外类型
  return Array.from({ length: n }, (_, i) => ev(startId + i, 'future_unknown_event'));
}

describe('brain 脑区映射与活跃度', () => {
  it('精确与前缀映射落对脑区；未知类型丢弃', () => {
    expect(regionOf('verdict_judged')?.key).toBe('orbitofrontal');
    expect(regionOf('memory_recalled')?.key).toBe('hippocampus');
    expect(regionOf('memory_atom_created')?.key).toBe('hippocampus'); // memory_* 前缀
    expect(regionOf('tool_result')?.key).toBe('cerebellum');
    expect(regionOf('future_unknown_event')).toBeNull();
  });

  it('二百二十补三漏网类型：受审执行两态→小脑（error 级亮红环）/ 并行子图→前额叶', () => {
    expect(regionOf('execution_result')?.key).toBe('cerebellum');
    expect(regionOf('execution_error')?.key).toBe('cerebellum');
    expect(regionOf('chain_parallel')?.key).toBe('prefrontal');
    // execution_error 是 error 级：所在脑区状态环染红（realrun.go level="error"）
    const st = regionStates([ev(1, 'execution_error', { cmd: 'x', error: 'boom' }, 'error')], 1);
    expect(st.cerebellum.status).toBe('error');
  });

  it('二期补映射：clarify→丘脑 / 会话收尾→前额叶 / 报告质量门→眶额叶 / 受审执行→小脑', () => {
    expect(regionOf('clarify_asked')?.key).toBe('thalamus');
    expect(regionOf('session_finished')?.key).toBe('prefrontal');
    expect(regionOf('report_violation')?.key).toBe('orbitofrontal');
    expect(regionOf('report_superseded')?.key).toBe('orbitofrontal');
    expect(regionOf('remediation_executed')?.key).toBe('cerebellum');
    expect(regionOf('execution_degraded')?.key).toBe('cerebellum');
  });

  it('一百五十五真机对拍补盲区：llm_usage→语言区 / 链编排→前额叶 / 上下文面→海马 / 配对泄漏·MCP 池错→小脑', () => {
    expect(regionOf('llm_usage')?.key).toBe('language');
    expect(regionOf('notify_skipped')?.key).toBe('language');
    expect(regionOf('todo_updated')?.key).toBe('prefrontal');
    expect(regionOf('chain_triggered')?.key).toBe('prefrontal');
    expect(regionOf('chain_node')?.key).toBe('prefrontal');
    expect(regionOf('chain_condition')?.key).toBe('prefrontal');
    expect(regionOf('chain_execute_blocked')?.key).toBe('basal');
    expect(regionOf('context_composition')?.key).toBe('hippocampus');
    expect(regionOf('history_compacted')?.key).toBe('hippocampus');
    expect(regionOf('tool_pairing_leak')?.key).toBe('cerebellum');
    expect(regionOf('mcp_pool_error')?.key).toBe('cerebellum');
    expect(regionOf('credential_used')?.key).toBe('cerebellum');
    expect(regionOf('artifact_registered')?.key).toBe('cerebellum');
    expect(regionOf('queue_abandoned')?.key).toBe('thalamus');
    expect(regionOf('queue_removed')?.key).toBe('thalamus');
  });

  it('活跃度：计数与 sqrt 归一（最大区=1，零事件区=0 且仍在解剖位）', () => {
    const events = [
      ev(1, 'tool_call'), ev(2, 'tool_result'), ev(3, 'tool_call'), ev(4, 'tool_result'),
      ev(5, 'verdict_judged'),
    ];
    const acts = regionActivities(events, events.length);
    const cerebellum = acts.find((a) => a.region.key === 'cerebellum')!;
    const orbito = acts.find((a) => a.region.key === 'orbitofrontal')!;
    const thalamus = acts.find((a) => a.region.key === 'thalamus')!;
    expect(cerebellum.count).toBe(4);
    expect(cerebellum.magnitude).toBe(1);
    expect(orbito.magnitude).toBeCloseTo(Math.sqrt(1 / 4));
    expect(thalamus.count).toBe(0);
    expect(thalamus.magnitude).toBe(0);
    expect(acts).toHaveLength(9); // 解剖位恒在
  });

  it('回放截断：cutoff 切片只计窗内事件；recent 倒序取最近', () => {
    const events = [ev(1, 'tool_call'), ev(2, 'intent_routed'), ev(3, 'tool_result')];
    const half = regionActivities(events, 2);
    expect(half.find((a) => a.region.key === 'cerebellum')!.count).toBe(1);
    expect(half.find((a) => a.region.key === 'thalamus')!.count).toBe(1);
    expect(projectionActive(events, 2)).toBe(true);
    expect(projectionActive(events, 1)).toBe(false);
    const full = regionActivities(events, 3);
    expect(full.find((a) => a.region.key === 'cerebellum')!.recent[0].id).toBe(3);
  });

  it('事件卡文本：时间+类型+摘要位（preview 优先，tool_call/tool_result 取 tool；intent 取 target）', () => {
    expect(eventCardText(ev(1, 'memory_recalled', { preview: '患者档案…' }))).toContain('memory_recalled — 患者档案…');
    expect(eventCardText(ev(2, 'tool_call', { tool: 'get_logs' }))).toContain('— get_logs');
    expect(eventCardText(ev(3, 'reasoning'))).toMatch(/^10:00:00 reasoning$/);
    expect(eventCardText(ev(4, 'intent_routed', { target: 'k8s-diag' }))).toContain('— k8s-diag');
    expect(eventCardText(ev(5, 'session_finished', { reason: 'token_budget_exhausted' }))).toContain('token_budget_exhausted');
  });

  it('一百五十五对拍：session_finished 真实两态键（正常 {status} / 失败 {error}）+ tool_result 摘要', () => {
    // 215 实弹形状：正常收尾只有 status 键；失败收尾只有 error 键——reason 键在真机不存在
    expect(eventCardText(ev(6, 'session_finished', { status: 'succeeded' }))).toContain('— succeeded');
    expect(eventCardText(ev(7, 'session_finished', { error: '预算已耗尽' }))).toContain('— 预算已耗尽');
    expect(eventCardText(ev(8, 'tool_result', { tool: 'get_logs', latency_ms: 120 }))).toContain('— get_logs');
    expect(eventCardText(ev(9, 'llm_usage', { model: 'glm-4.6' }))).toContain('— glm-4.6');
  });

  it('二百二十对拍：execution_error/result 真实载荷键（realrun.go {seq,cmd,host,error|output}）', () => {
    expect(eventCardText(ev(10, 'execution_error', { seq: 1, cmd: 'rm -rf /tmp/x', error: '拒绝执行' }))).toContain('rm -rf /tmp/x — 拒绝执行');
    expect(eventCardText(ev(11, 'execution_result', { seq: 2, cmd: 'uptime', output: 'load average: 0.1' }))).toContain('uptime — load average: 0.1');
    expect(eventCardText(ev(12, 'execution_result', { seq: 3, cmd: 'df -h' }))).toContain('— df -h');
  });
});

describe('brain 盲区显形与异常判定（批次二百二十）', () => {
  it('unmappedEvents 只收 regionOf 不认识的窗内事件，cutoff 截断生效', () => {
    const events = [
      ev(1, 'tool_call'),
      ev(2, 'future_unknown_event'),
      ev(3, 'intent_routed'),
      ev(4, 'another_unknown'),
    ];
    expect(unmappedEvents(events, 4).map((e) => e.id)).toEqual([2, 4]);
    expect(unmappedEvents(events, 2).map((e) => e.id)).toEqual([2]); // 截断点前
    expect(unmappedEvents([ev(5, 'chain_parallel')], 1)).toHaveLength(0); // 已映射不算盲区
  });

  it('eventIsAnomaly：error 级或环节失败=true；普通事件/普通收尾=false', () => {
    expect(eventIsAnomaly(ev(1, 'execution_error', {}, 'error'))).toBe(true);
    expect(eventIsAnomaly(ev(2, 'step_finished', { status: 'failed' }))).toBe(true);
    expect(eventIsAnomaly(ev(3, 'tool_result', { tool: 'x' }))).toBe(false);
    expect(eventIsAnomaly(ev(4, 'session_finished', { error: '预算耗尽' }))).toBe(false); // 会话收尾非条目异常（payload 无 level）
    expect(eventIsAnomaly(ev(5, 'step_finished', { status: 'succeeded' }))).toBe(false);
  });
});

describe('brain 状态外环（批次一百五十二）', () => {
  it('error 级事件染红所在脑区；环节失败记前额叶（调度责任）', () => {
    const events = [
      ev(1, 'tool_result', { tool: 'x' }, 'error'),
      ev(2, 'step_finished', { status: 'failed' }),
    ];
    const st = regionStates(events, events.length);
    expect(st.cerebellum.status).toBe('error');
    expect(st.prefrontal.status).toBe('error');
    expect(st.language.status).toBe('normal'); // 语言区只管产出，不替调度背锅
  });

  it('审批提请未决=琥珀；裁决后回正常', () => {
    const pending = [ev(1, 'approval_requested', { approval_id: 'a1' })];
    expect(regionStates(pending, 1).basal.status).toBe('waiting');
    const settled = [...pending, ev(2, 'approval_decided', { approval_id: 'a1' })];
    expect(regionStates(settled, 2).basal.status).toBe('normal');
  });

  it('呼吸判定：窗尾 3 条内有活动=true，久远活动=false', () => {
    const stale = [ev(1, 'tool_call'), ...filler(9, 2)];
    expect(regionStates(stale, stale.length).cerebellum.breathing).toBe(false);
    const fresh = [...filler(8, 2), ev(99, 'tool_call')];
    expect(regionStates(fresh, fresh.length).cerebellum.breathing).toBe(true);
  });
});

describe('brain 通路族谱（批次一百五十二）', () => {
  it('通路计数与 sqrt 归一（最忙通路=1）；delta 流不点亮通路', () => {
    const events = [
      ev(1, 'tool_call'), ev(2, 'tool_call'), ev(3, 'tool_call'),
      ev(4, 'intent_routed'), ev(5, 'verdict_judged'), ev(6, 'report_delta'),
    ];
    const pws = pathwayStates(events, events.length);
    const tools = pws.find((p) => p.pathway.key === 'tools')!;
    const route = pws.find((p) => p.pathway.key === 'route')!;
    expect(tools.count).toBe(3);
    expect(tools.intensity).toBe(1);
    expect(route.count).toBe(1);
    expect(route.intensity).toBeCloseTo(Math.sqrt(1 / 3));
    const lang = pws.find((p) => p.pathway.key === 'lang')!;
    expect(lang.count).toBe(0); // report_delta 不是通路触发型事件
    expect(lang.intensity).toBe(0);
  });

  it('空窗：全部通路计数 0 且不点亮', () => {
    const pws = pathwayStates([], 0);
    expect(pws).toHaveLength(8);
    expect(pws.every((p) => p.count === 0 && p.intensity === 0)).toBe(true);
  });
});

describe('brain 聚合统计（批次一百五十二）', () => {
  it('按类型计数排序、错误计数、tool_result 时延合计', () => {
    const list = [
      ev(1, 'tool_call', { tool: 'a' }),
      ev(2, 'tool_result', { latency_ms: 120 }),
      ev(3, 'tool_result', { latency_ms: 80 }),
      ev(4, 'dispatch_denied', {}, 'error'),
    ];
    const s = regionStats(list);
    expect(s.count).toBe(4);
    expect(s.errors).toBe(1);
    expect(s.byType[0]).toEqual({ type: 'tool_result', count: 2 });
    expect(s.latencySum).toBe(200);
    expect(s.latencyCount).toBe(2);
    expect(s.firstAt).toBe('2026-10-05T10:00:00Z');
  });

  it('regionEvents 按 cutoff 与脑区过滤', () => {
    const list = [
      ev(1, 'tool_call'), ev(2, 'intent_routed'), ev(3, 'tool_result'), ev(4, 'dispatch_denied'),
    ];
    expect(regionEvents(list, 2, 'cerebellum')).toHaveLength(1);
    expect(regionEvents(list, 4, 'cerebellum')).toHaveLength(2);
    expect(regionEvents(list, 4, 'amygdala')).toHaveLength(1);
    expect(regionEvents(list, 4, 'thalamus')).toHaveLength(1);
  });
});

describe('brain 基线对比（批次一百五十二，本地样本桶）', () => {
  afterEach(() => localStorage.clear());

  it('分布与 REGION_DEFS 对齐；未映射事件不计', () => {
    const dist = regionDistribution([ev(1, 'tool_call'), ev(2, 'intent_routed'), ev(3, 'future_unknown_event')]);
    expect(dist[REGION_DEFS.findIndex((r) => r.key === 'cerebellum')]).toBe(1);
    expect(dist[REGION_DEFS.findIndex((r) => r.key === 'thalamus')]).toBe(1);
    expect(dist.reduce((a, b) => a + b, 0)).toBe(2);
  });

  it('样本按会话 id upsert；<3 不出均值；同会话重开不重复累积', () => {
    const d = regionDistribution([ev(1, 'tool_call')]);
    expect(recordSample('k8s', 's1', d).mean).toBeNull();
    recordSample('k8s', 's2', d);
    const third = recordSample('k8s', 's3', d);
    expect(third.samples).toBe(3);
    expect(third.mean).not.toBeNull();
    expect(recordSample('k8s', 's3', d).samples).toBe(3); // upsert 幂等
    expect(baselineMeanFor('k8s').samples).toBe(3);
    expect(baselineMeanFor('nope').mean).toBeNull();
  });

  it('baselineDelta 占比偏差百分数；基线缺失/零占比回 null 不硬造', () => {
    const mean = [3, 1, 1, 1, 1, 1, 1, 3, 1]; // 合计 13，小脑（idx7）基线占比 3/13
    const idx = REGION_DEFS.findIndex((r) => r.key === 'cerebellum');
    expect(baselineDelta(6, 13, mean, idx)).toBe(100); // 6/13 vs 3/13 → +100%
    expect(baselineDelta(3, 13, mean, idx)).toBe(0);
    expect(baselineDelta(6, 13, null, idx)).toBeNull();
    expect(baselineDelta(6, 13, REGION_DEFS.map(() => 0), idx)).toBeNull();
  });
});
