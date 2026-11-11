// 金标准快照测试（批次五百五十六 P3-b task-4d1）：timeline 派生族投影输出
// 对照搬迁前旧实现固化的 timelineDerived.golden.json（实现体搬迁 ⇔ 快照漂移即红）。
// 夹具刻意非空且走真实分支（审计聚合/重试折叠/壳合并/排队四态/轮组收尾）——
// 空数组恒绿是本仓已记录的失败模式，此处不用。
// 语义断言（toMatchObject/toBe）与快照对照并存：语义钉行为，快照钉搬迁等价。
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { obsFromEvent, programOf, spillHintOf, unwrapToolResult } from './mappers';
import { buildRounds } from './rounds';
import { findTextOf, obsFindText } from './findText';
import { pendingQueueCount, queueStateOf } from './queueState';
import { aggregateAuditNotices, collapseRetriedSteps, mergeGeneralistShells } from './postprocess';
import type { TimelineItem, WireEvent } from '../../types/domain';

const goldenPath = join(dirname(fileURLToPath(import.meta.url)), 'timelineDerived.golden.json');
const golden = JSON.parse(readFileSync(goldenPath, 'utf-8')) as Record<string, unknown>;

const ev = (id: number, type: string, payload: Record<string, unknown> = {}, occurred_at = ''): WireEvent =>
  ({ id, type, level: 'info', session_id: 's1', occurred_at, payload }) as unknown as WireEvent;

const stepItem = (
  id: number,
  agent: string,
  status: string,
  extra: Record<string, unknown> = {},
  observations: unknown[] = [],
): TimelineItem =>
  ({
    kind: 'step',
    node: { step: { id, agent_slug: agent, status }, observations, ...extra },
  }) as unknown as TimelineItem;

describe('mappers 投影对照金标准快照', () => {
  it('obsFromEvent：reasoning→thought / text→reply / 报告形态→null', () => {
    const cases = [
      ev(1, 'reasoning', { text: '想一下', agent: 'obs', iteration: 2 }),
      ev(2, 'text', { text: '中间答复', agent: 'obs' }),
      ev(3, 'text', { text: '{"agent_name":"a","conclusion":"c","confidence":"high"}' }), // 报告形态 → null
      ev(4, 'tool_call', { tool: 'run_shell', args: '{"cmd":"df"}', agent: 'act', call_id: 'c9' }),
    ];
    const out = cases.map(obsFromEvent);
    expect(out).toEqual(golden['mappers.obsFromEvent']);
    expect(out[0]).toMatchObject({ type: 'thought', text: '想一下', iteration: 2 });
    expect(out[1]).toMatchObject({ type: 'reply', text: '中间答复' });
    expect(out[2]).toBeNull();
    expect(out[3]).toMatchObject({ type: 'tool-call', tool: 'run_shell', callId: 'c9' });
  });

  it('unwrapToolResult：MCP 信封剥壳并美化内层 JSON；非 JSON 原样', () => {
    const envelope = JSON.stringify({ content: [{ type: 'text', text: '{"ok":true,"items":[1,2]}' }] });
    expect(unwrapToolResult(envelope)).toBe(golden['mappers.unwrapToolResult.envelope']);
    expect(unwrapToolResult(envelope)).toContain('"ok": true'); // 美化后的内层 JSON，非信封原文
    expect(unwrapToolResult('not-json{')).toBe('not-json{');
    expect(unwrapToolResult('')).toBe('');
  });

  it('spillHintOf：截断提示解析出 locator；无提示恒 truncated=false', () => {
    const out = [
      spillHintOf('输出超预算已截断，全文已存档 spill:ops.log'),
      spillHintOf('输出超预算已截断'),
      spillHintOf('正常输出'),
    ];
    expect(out).toEqual(golden['mappers.spillHintOf']);
    expect(out[0]).toEqual({ locator: 'ops.log', truncated: true });
    expect(out[2]).toEqual({ truncated: false });
  });

  it('programOf：仅 run_program 且 program 非空才出面', () => {
    const out = [
      programOf('run_program', '{"program":"console.log(1)"}'),
      programOf('run_shell', '{"program":"x"}'),
      programOf('run_program', '{}'),
    ];
    // 快照经 JSON 往返 undefined→null，归一化后对照；undefined 语义由下行断言钉住。
    expect(out.map((v) => v ?? null)).toEqual(golden['mappers.programOf']);
    expect(out[0]).toBe('console.log(1)');
    expect(out[1]).toBeUndefined();
    expect(out[2]).toBeUndefined();
  });
});

describe('rounds 投影（timeline 路线）对照金标准快照', () => {
  const userMsg = {
    kind: 'user-msg',
    text: '帮我巡检',
    queued: false,
    consumed: false,
    takeover: false,
    dropped: false,
    removed: false,
    ev: ev(1, 'user_input'),
  } as unknown as TimelineItem;
  const work = [
    stepItem(10, 'obs', 'succeeded', {}, [{ type: 'tool-call', agent: 'obs', tool: 'run_shell', args: '{}' }]),
    stepItem(11, 'act', 'succeeded', { usage: { prompt: 100, completion: 50, calls: 1 } }),
  ];
  const closer = (status: string): WireEvent =>
    ev(9, 'session_finished', { status }, '2026-11-11T00:00:10Z');

  it('收尾轮：用户气泡外露 + 轮组折叠 succeeded/collapsible', () => {
    const segs = buildRounds([userMsg, ...work], [closer('succeeded')]);
    expect(segs).toEqual(golden['rounds.succeeded']);
    expect(segs.length).toBe(2);
    expect(segs[0]).toMatchObject({ kind: 'item', count: 1 });
    expect(segs[1]).toMatchObject({ kind: 'group', status: 'succeeded', count: 2, collapsible: true });
    expect(segs[1].stats).toEqual({ tools: 1, approvals: 0, tokens: 150 });
  });

  it('失败轮默认展开；无收尾=live 恒展开', () => {
    const failed = buildRounds([...work], [closer('failed')]);
    expect(failed).toEqual(golden['rounds.failed']);
    expect(failed.length).toBe(1);
    expect(failed[0]).toMatchObject({ status: 'failed', collapsible: false });
    const live = buildRounds([...work], []);
    expect(live).toEqual(golden['rounds.live']);
    expect(live[0]).toMatchObject({ status: 'live', collapsible: false });
  });
});

describe('findText 投影对照金标准快照', () => {
  it('obsFindText：tool-call 拼 tool+args；step 项拼接 agent 与观测文本', () => {
    const obs = { type: 'tool-call', agent: 'a', tool: 'run_shell', args: '{"cmd":"df"}' } as const;
    expect(obsFindText(obs)).toBe(golden['findText.obsFindText']);
    expect(obsFindText(obs)).toBe('run_shell {"cmd":"df"}');
    const itStep = stepItem(1, 'obs-agent', 'succeeded', { confidence: 'high' }, [obs]);
    const text = findTextOf(itStep);
    expect(text).toBe(golden['findText.step']);
    expect(text).toContain('obs-agent');
    expect(text).toContain('run_shell');
  });

  it('notice 项取 text 本体', () => {
    const n = { kind: 'notice', level: 'info', subtle: true, text: '预算余量 80%', ev: ev(1, 'x') } as unknown as TimelineItem;
    expect(findTextOf(n)).toBe(golden['findText.notice']);
    expect(findTextOf(n)).toBe('预算余量 80%');
  });
});

describe('queueState 投影对照金标准快照', () => {
  const queuedInput = (id: number, text: string): WireEvent =>
    ev(id, 'user_input', { text, queued: true });

  it('排队四态：consumed / removed / dropped / 仍排队', () => {
    const consumed = [queuedInput(1, '重启服务'), ev(2, 'session_created')];
    expect({ state: queueStateOf(consumed[0], consumed), count: pendingQueueCount(consumed) }).toEqual(
      golden['queueState.consumed'],
    );
    expect(queueStateOf(consumed[0], consumed).consumed).toBe(true);
    expect(pendingQueueCount(consumed)).toBe(0);

    const removed = [queuedInput(1, '重启服务'), ev(2, 'queue_removed', { text: '重启' })];
    expect({ state: queueStateOf(removed[0], removed), count: pendingQueueCount(removed) }).toEqual(
      golden['queueState.removed'],
    );
    expect(queueStateOf(removed[0], removed).removed).toBe(true);
    expect(pendingQueueCount(removed)).toBe(0);

    const dropped = [queuedInput(1, '重启服务'), ev(2, 'session_finished', { status: 'cancelled' })];
    expect({ state: queueStateOf(dropped[0], dropped), count: pendingQueueCount(dropped) }).toEqual(
      golden['queueState.dropped'],
    );
    expect(queueStateOf(dropped[0], dropped).dropped).toBe(true);
    expect(pendingQueueCount(dropped)).toBe(0);

    const pending = [queuedInput(1, '重启服务')];
    expect({ state: queueStateOf(pending[0], pending), count: pendingQueueCount(pending) }).toEqual(
      golden['queueState.pending'],
    );
    expect(queueStateOf(pending[0], pending)).toMatchObject({ queued: true, consumed: false, removed: false, dropped: false });
    expect(pendingQueueCount(pending)).toBe(1);
  });

  it('混合序列：已续跑不计，仍排队的计入', () => {
    const mixed = [queuedInput(1, 'A'), ev(2, 'session_created'), queuedInput(3, 'B')];
    expect({ count: pendingQueueCount(mixed), state: queueStateOf(mixed[2], mixed) }).toEqual(
      golden['queueState.mixed'],
    );
    expect(pendingQueueCount(mixed)).toBe(1);
  });
});

describe('postprocess 投影对照金标准快照', () => {
  const audit = (text: string): TimelineItem =>
    ({ kind: 'notice', level: 'info', subtle: true, text, ev: ev(1, 'operation_audited') }) as unknown as TimelineItem;

  it('aggregateAuditNotices：连续 auto_proceed 审计行聚合为带计数汇总', () => {
    const items = [
      audit('操作审计：工具调用 run_shell → 自动放行（只读白名单）'),
      audit('操作审计：工具调用 run_shell → 自动放行（只读白名单）'),
      audit('操作审计：工具调用 kubectl → 自动放行（只读白名单）'),
      audit('预算余量 80%'), // 非审计模板：断 run，原样保留
    ];
    const out = aggregateAuditNotices(items);
    expect(out).toEqual(golden['postprocess.aggregate']);
    expect(out.length).toBe(2);
    expect(out[0]).toMatchObject({ kind: 'notice', subtle: true });
    expect((out[0] as { text: string }).text).toBe(
      '操作审计：3 次工具调用全部自动放行（只读白名单）：run_shell×2、kubectl',
    );
    expect((out[1] as { text: string }).text).toBe('预算余量 80%');
  });

  it('collapseRetriedSteps：同 agent 失败→成功折叠为 retries；跨轮界不折', () => {
    const failed = stepItem(1, 'heal', 'failed', {}, []);
    (failed as { node: { step: { error: string } } }).node.step.error = '连接超时';
    const ok = stepItem(2, 'heal', 'succeeded', {}, []);
    const folded = collapseRetriedSteps([failed, ok]);
    expect(folded).toEqual(golden['postprocess.collapse.folded']);
    expect(folded.length).toBe(1);
    expect((folded[0] as { node: { retries?: { count: number; errors: string[] } } }).node.retries).toEqual({
      count: 1,
      errors: ['连接超时'],
    });

    // user-msg 断链：跨轮的同名失败不是重试。
    const userMsg = {
      kind: 'user-msg', text: '再来', queued: false, consumed: false,
      takeover: false, dropped: false, removed: false, ev: ev(5, 'user_input'),
    } as unknown as TimelineItem;
    const failed2 = stepItem(3, 'heal', 'failed', {}, []);
    const ok2 = stepItem(4, 'heal', 'succeeded', {}, []);
    const crossRound = collapseRetriedSteps([failed, userMsg, failed2, ok2]);
    expect(crossRound).toEqual(golden['postprocess.collapse.crossRound']);
    expect(crossRound.length).toBe(3); // 跨轮失败不折；新一轮内 failed2→ok2 折 1 次
    expect((crossRound[0] as { node: { retries?: unknown } }).node.retries).toBeUndefined(); // 跨轮失败原样保留
    expect((crossRound[2] as { node: { retries?: { count: number; errors: string[] } } }).node.retries).toEqual({
      count: 1,
      errors: ['运行失败（含重试）'], // failed2 未带 error → 默认文案
    });
  });

  it('mergeGeneralistShells：零观测流程壳删除，置信度搬运到子环节', () => {
    const shell = stepItem(1, 'platform/generalist', 'succeeded', { confidence: '高' }, []);
    const child = stepItem(2, 'platform/generalist', 'succeeded', {}, []);
    (child as { node: { step: { parent_step_id: number } } }).node.step.parent_step_id = 1;
    const merged = mergeGeneralistShells([shell, child]);
    expect(merged).toEqual(golden['postprocess.mergeGeneralist']);
    expect(merged.length).toBe(1); // 壳被丢，只剩子环节
    expect((merged[0] as { node: { confidence?: string } }).node.confidence).toBe('高');
  });
});
