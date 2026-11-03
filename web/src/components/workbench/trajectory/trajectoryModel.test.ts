// 运行轨迹投影模型判据（批次四百五十五）。
//
// 判据打在**真正被读取的量**上：
//   · kind 分类（事件类型 → 泳道）；
//   · tool_call/tool_result 按 call_id 合成一行、耗时取实测 latency_ms；
//   · **无实测耗时不得估算**（octop 的 duration 模式是编的，本仓不抄）；
//   · call_id 缺失时**不合并**（错配比不分更坏）；
//   · step_started/step_finished 按 step_id 合成；
//   · 指标口径单源（轮次=输入事件数、环节=distinct step、工具调用=调用事件数）。
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import type { WireEvent } from '../../../types/domain';
import {
  aggregateMetrics,
  buildTrajectoryRows,
  classifyEvent,
  eventTime,
  laneForKind,
  titleOf,
} from './trajectoryModel';

function ev(
  id: number,
  type: string,
  payload: Record<string, unknown> = {},
  opts: { level?: 'info' | 'warn' | 'error'; at?: string; stepId?: number } = {},
): WireEvent {
  return {
    id,
    type,
    level: opts.level ?? 'info',
    session_id: 's1',
    case_id: 'c1',
    step_id: opts.stepId,
    payload,
    occurred_at: opts.at ?? new Date(1700000000000 + id * 1000).toISOString(),
  };
}

describe('trajectoryModel', () => {
  it('classifyEvent 把事件类型映到 kind', () => {
    expect(classifyEvent(ev(1, 'user_input'))).toBe('user');
    expect(classifyEvent(ev(2, 'tool_call'))).toBe('tool');
    expect(classifyEvent(ev(3, 'step_started'))).toBe('step');
    expect(classifyEvent(ev(4, 'approval_requested'))).toBe('approval');
    expect(classifyEvent(ev(5, 'chain_node'))).toBe('chain');
    expect(classifyEvent(ev(6, 'text_delta'))).toBe('assistant');
    expect(classifyEvent(ev(7, 'some_unknown_event'))).toBe('system');
  });

  it('laneForKind 分三条泳道且覆盖全部 kind', () => {
    const kinds = ['user', 'assistant', 'tool', 'step', 'approval', 'chain', 'system'] as const;
    const lanes = kinds.map(laneForKind);
    expect(new Set(lanes).size).toBe(3);
  });

  it('tool_call 与 tool_result 按 call_id 合成一行，耗时取实测值', () => {
    const rows = buildTrajectoryRows([
      ev(1, 'tool_call', { call_id: 'x1', tool: 'shell_execute', args: 'ls -la' }),
      ev(2, 'tool_result', { call_id: 'x1', tool: 'shell_execute', result: 'ok', latency_ms: 120 }),
    ]);
    expect(rows).toHaveLength(1);
    expect(rows[0].durationMs).toBe(120);
    expect(rows[0].eventIds).toEqual([1, 2]);
    expect(rows[0].detail).toBe('ok');
  });

  it('call_id 缺失时不合并（宁可两行也不猜配对）', () => {
    const rows = buildTrajectoryRows([
      ev(1, 'tool_call', { tool: 'a' }),
      ev(2, 'tool_result', { tool: 'a' }),
    ]);
    expect(rows).toHaveLength(2);
  });

  it('无实测耗时时 durationMs 为 undefined（不按体积估算）', () => {
    const rows = buildTrajectoryRows([ev(1, 'tool_call', { call_id: 'x1', tool: 'a', args: 'x'.repeat(500) })]);
    expect(rows[0].durationMs).toBeUndefined();
  });

  // ⭐ 这条是「不估算」保证的**真正判定点**：tool_result 到了但没有 latency_ms 时，
  // 绝不能拿结果体积反推一个时长出来（octop 的 duration 模式正是这么做的）。
  // 少这一条，突变「缺耗时按体积估算」会存活——变异打不到点上 = 判据有洞。
  it('tool_result 缺 latency_ms 时耗时不估算（不拿结果体积反推）', () => {
    const rows = buildTrajectoryRows([
      ev(1, 'tool_call', { call_id: 'x1', tool: 'a' }),
      ev(2, 'tool_result', { call_id: 'x1', tool: 'a', result: 'r'.repeat(500) }),
    ]);
    expect(rows).toHaveLength(1);
    expect(rows[0].durationMs).toBeUndefined();
  });

  it('step_finished 缺 latency_ms 时耗时不估算', () => {
    const rows = buildTrajectoryRows([
      ev(1, 'step_started', { agent: 'a' }, { stepId: 3 }),
      ev(2, 'step_finished', { status: 'succeeded' }, { stepId: 3 }),
    ]);
    expect(rows[0].durationMs).toBeUndefined();
  });

  it('step_started 与 step_finished 按 step_id 合成', () => {
    const rows = buildTrajectoryRows([
      ev(1, 'step_started', { agent: 'k8s', label: '采集' }, { stepId: 7 }),
      ev(2, 'step_finished', { agent: 'k8s', status: 'succeeded', latency_ms: 300 }, { stepId: 7 }),
    ]);
    expect(rows).toHaveLength(1);
    expect(rows[0].durationMs).toBe(300);
    expect(rows[0].eventIds).toEqual([1, 2]);
  });

  it('行按实测时刻升序', () => {
    const rows = buildTrajectoryRows([
      ev(2, 'text_delta', {}, { at: new Date(1700000005000).toISOString() }),
      ev(1, 'user_input', {}, { at: new Date(1700000000000).toISOString() }),
    ]);
    expect(rows[0].kind).toBe('user');
    expect(rows[1].kind).toBe('assistant');
  });

  it('aggregateMetrics 口径单源：轮次/环节/工具调用/失败', () => {
    const rows = buildTrajectoryRows([
      ev(1, 'user_input'),
      ev(2, 'user_input'),
      ev(3, 'step_started', { agent: 'a' }, { stepId: 1 }),
      ev(4, 'step_finished', { status: 'succeeded' }, { stepId: 1 }),
      ev(5, 'step_started', { agent: 'b' }, { stepId: 2 }),
      ev(6, 'step_finished', { status: 'succeeded' }, { stepId: 2 }),
      ev(7, 'tool_call', { call_id: 'c1', tool: 't' }),
      ev(8, 'tool_result', { call_id: 'c1', tool: 't', latency_ms: 5 }),
      ev(9, 'execution_error', { tool: 't' }, { level: 'error' }),
    ]);
    const m = aggregateMetrics(rows);
    expect(m.rounds).toBe(2);
    expect(m.steps).toBe(2); // distinct step_id，不是事件数（4）
    expect(m.toolCalls).toBe(1);
    expect(m.errors).toBe(1);
    expect(m.spanMs).toBeGreaterThan(0);
  });

  it('eventTime 对非法时刻回落 0（排序仍稳定，不产生 NaN）', () => {
    expect(eventTime({ ...ev(1, 'text'), occurred_at: 'not-a-date' })).toBe(0);
  });

  // ── 事件名人话化（批次四百七十二）──
  //
  // 缺陷本体：titleOf 的 case 清单是**手写枚举**，后端新增事件类型时前端不自动跟上
  // ⇒ 未覆盖的类型落进 default ⇒ 事件名列显**内部英文标识**
  // （实弹：账本里「turn_started」「context_composition」混在中文行里）。
  it('已知事件类型显人话（不留内部英文标识）', () => {
    const cases: [string, string][] = [
      ['turn_started', '本轮开始'],
      ['turn_ended', '本轮结束'],
      ['context_composition', '上下文构成'],
      ['user_input', '用户输入'],
      ['session_created', '会话创建'],
      ['llm_usage', '用量结算'],
      ['intent_routed', '意图路由'],
      ['report_delta', '报告增量'],
    ];
    for (const [type, want] of cases) {
      const ev = { id: 1, type, payload: {} } as unknown as WireEvent;
      expect(titleOf(ev)).toBe(want);
    }
  });

  it('未知事件类型也不显内部英文标识（拆词兜底，不把 snake_case 怼到用户脸上）', () => {
    const ev = { id: 1, type: 'brand_new_event_kind', payload: {} } as unknown as WireEvent;
    const title = titleOf(ev);
    // 不是原始标识本身（内部标识对运维无意义），但也不是空。
    expect(title).not.toBe('brand_new_event_kind');
    expect(title.length).toBeGreaterThan(0);
    expect(title).not.toMatch(/_/); // 拆词后不应残留下划线
  });

  it('账本里不出现裸英文事件名（端到端口径：所有行的标题都应是中文/可读）', () => {
    const events = [
      { id: 1, type: 'turn_started', payload: {} },
      { id: 2, type: 'user_input', payload: {} },
      { id: 3, type: 'context_composition', payload: {} },
      { id: 4, type: 'turn_ended', payload: {} },
    ] as unknown as WireEvent[];
    const rows = buildTrajectoryRows(events);
    for (const r of rows) {
      expect(r.title).not.toMatch(/^[a-z][a-z_]+$/); // 纯 snake_case 英文标识 ⇒ 失败
    }
  });
});
