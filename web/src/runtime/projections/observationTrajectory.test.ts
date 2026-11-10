// 等价性测试（批次五百五十六 P3-b）：observationRounds / trajectoryModel 投影转调版 ⇔ 旧实现。
// 注意：observationRounds 的 buildRounds（ObservationVM→RoundVM）与 rounds.ts 的
// buildRounds（TimelineItem→RoundSegment）同名不同义，断言只写本文件 import 的路线。
import { describe, expect, it } from 'vitest';
import { buildRounds, groupByAgent } from './observationRounds';
import {
  buildRounds as oldBuildRounds,
  groupByAgent as oldGroupByAgent,
} from '../../utils/rounds';
import { aggregateMetrics, buildTrajectoryRows, laneForKind } from './trajectoryModel';
import {
  aggregateMetrics as oldAggregateMetrics,
  buildTrajectoryRows as oldBuildTrajectoryRows,
  laneForKind as oldLaneForKind,
} from '../../components/workbench/trajectory/trajectoryModel';
import type { ObservationVM, WireEvent } from '../../types/domain';

describe('observationRounds 投影（ObservationVM 路线）与旧实现等价', () => {
  const thought = (text: string, iteration = 1): ObservationVM =>
    ({ type: 'thought', agent: 'main', text, iteration }) as ObservationVM;
  const call = (callId: string, iteration = 1): ObservationVM =>
    ({ type: 'tool-call', agent: 'main', tool: 'run_shell', args: '{"cmd":"df"}', callId, iteration }) as ObservationVM;
  const result = (callId: string, output: string): ObservationVM =>
    ({ type: 'tool-result', agent: 'main', tool: 'run_shell', output, callId, latencyMs: 42 }) as ObservationVM;

  it('思考+调用+返回同轮；callId 配对回填 output/latency', () => {
    const items = [thought('先想想', 1), call('c1', 1), result('c1', '磁盘正常')];
    const r = buildRounds(items);
    expect(JSON.stringify(r)).toBe(JSON.stringify(oldBuildRounds(items)));
    expect(r.rounds.length).toBe(1);
    expect(r.rounds[0]).toMatchObject({ iteration: 1, thought: '先想想' });
    expect(r.rounds[0].calls.length).toBe(1);
    expect(r.rounds[0].calls[0]).toMatchObject({ tool: 'run_shell', callId: 'c1', output: '磁盘正常', latencyMs: 42 });
    expect(r.others.length).toBe(0);
  });

  it('孤儿 tool-result（无前置轮）兜底单独成轮，数据不丢', () => {
    const orphan = result('ghost', '孤儿输出');
    const r = buildRounds([orphan]);
    expect(JSON.stringify(r)).toBe(JSON.stringify(oldBuildRounds([orphan])));
    expect(r.rounds.length).toBe(1);
    expect(r.rounds[0].calls[0]).toMatchObject({ tool: 'run_shell', output: '孤儿输出' });
  });

  it('轮次语义不适用的事件（execution）原样进 others', () => {
    const exec = { type: 'execution', seq: 1, cmd: 'df -h', output: '', error: '' } as ObservationVM;
    const r = buildRounds([thought('x'), exec]);
    expect(r.others).toEqual([exec]);
    expect(JSON.stringify(r)).toBe(JSON.stringify(oldBuildRounds([thought('x'), exec])));
  });

  it('groupByAgent：按 agent 保序切分；execution 归 executor', () => {
    const items: ObservationVM[] = [
      { type: 'thought', agent: 'alpha', text: 'a1' },
      { type: 'thought', agent: 'beta', text: 'b1' },
      { type: 'thought', agent: 'alpha', text: 'a2' },
      { type: 'execution', seq: 1, cmd: 'x', output: '', error: '' },
    ] as ObservationVM[];
    const groups = groupByAgent(items);
    expect(JSON.stringify(groups)).toBe(JSON.stringify(oldGroupByAgent(items)));
    expect(groups.map((g) => g.agent)).toEqual(['alpha', 'beta', 'executor']);
    expect(groups[0].items.length).toBe(2);
    expect(groups[1].items.length).toBe(1);
    expect(groups[2].items.length).toBe(1);
  });
});

describe('trajectoryModel 投影与旧实现等价', () => {
  const T0 = '2026-11-11T00:00:00Z';
  const T1 = '2026-11-11T00:00:01Z';
  const T2 = '2026-11-11T00:00:03Z';
  const ev = (id: number, type: string, occurred_at: string, payload: Record<string, unknown> = {}, step_id?: number): WireEvent =>
    ({ id, type, level: 'info', session_id: 's1', occurred_at, payload, step_id }) as unknown as WireEvent;

  const events = [
    ev(1, 'user_input', T0, { text: '帮我巡检' }),
    ev(2, 'tool_call', T1, { tool: 'run_shell', args: '{"cmd":"df"}', call_id: 'k1', agent: 'act' }),
    ev(3, 'tool_result', T2, { tool: 'run_shell', result: '磁盘正常', call_id: 'k1', latency_ms: 120 }),
    ev(4, 'step_started', T1, { agent: 'obs' }, 5),
    ev(5, 'step_finished', T2, { status: 'succeeded', latency_ms: 300 }, 5),
  ];

  it('buildTrajectoryRows：tool_call+tool_result 按 call_id 合成一行（实测耗时）；step 起止合成一行', () => {
    const rows = buildTrajectoryRows(events);
    expect(JSON.stringify(rows)).toBe(JSON.stringify(oldBuildTrajectoryRows(events)));
    expect(rows.length).toBe(3); // 用户 + 工具(合成) + 环节(合成)
    const toolRow = rows.find((r) => r.kind === 'tool')!;
    expect(toolRow.id).toBe('__k1');
    expect(toolRow.eventIds).toEqual([2, 3]);
    expect(toolRow.durationMs).toBe(120); // 实测 latency，非估算
    expect(toolRow.title).toBe('调用 run_shell');
    const stepRow = rows.find((r) => r.kind === 'step')!;
    expect(stepRow.id).toBe('s5');
    expect(stepRow.eventIds).toEqual([4, 5]);
    expect(stepRow.durationMs).toBe(300);
    expect(stepRow.title).toBe('环节 · obs · succeeded');
  });

  it('aggregateMetrics：轮数=user 行数，工具调用只数「调用」行，步骤数=distinct step 行', () => {
    const rows = buildTrajectoryRows(events);
    const m = aggregateMetrics(rows);
    expect(JSON.stringify(m)).toBe(JSON.stringify(oldAggregateMetrics(rows)));
    expect(m).toMatchObject({ rounds: 1, toolCalls: 1, steps: 1, approvals: 0, errors: 0 });
    expect(m.spanMs).toBe(1000); // 合成行 occurredAt 取首事件（T1）——末行墙钟=T1-T0
  });

  it('laneForKind：user/system→0，assistant/step→1，tool/approval/chain→2', () => {
    expect(laneForKind('user')).toBe(0);
    expect(laneForKind('step')).toBe(1);
    expect(laneForKind('tool')).toBe(2);
    expect(laneForKind('approval')).toBe(oldLaneForKind('approval'));
  });
});
