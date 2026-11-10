// 等价性测试（批次五百五十六 P3-b）：钉住「thought 投影转调版 ⇔ utils/thoughtStream.ts 旧实现」。
// 夹具刻意非空且多形态：乱序 reasoning（考按事件 id 排序）、归附 step 的 agent_slug、
// 孤儿（step_id 缺失）保留 payload agent、空文本 reasoning 被跳过、llm_usage 的
// reasoning_tokens 归附、多片思考窗（终点=末片）、单片思考窗（终点顺延同环节下一事件）、
// 真流式活卡（deltas：live 标记 + 思考窗优先于环节收尾）。空数组断言是恒绿假测试，
// 本仓已记录的失败模式，此处不用。
import { describe, expect, it } from 'vitest';
import { streamAgents, thoughtStream } from './thought';
import { buildThoughtStream, streamAgents as oldStreamAgents } from '../../utils/thoughtStream';
import type { DeltaBucket, ThinkSpan } from '../../store/sessionStore';
import type { StepView } from '../../types/api';
import type { WireEvent } from '../../types/domain';

// step 2 running：活卡兜底不取 finished_at；step 1 succeeded 带 finished_at。
const steps = [
  { id: 1, seq: 1, status: 'succeeded', agent_slug: 'obs', finished_at: '2026-01-01T00:00:10' },
  { id: 2, seq: 2, status: 'running', agent_slug: 'act' },
] as unknown as StepView[];

// id 乱序给出（3 在 2 前），考实现是否按事件 id 排序。
const events = [
  { id: 3, type: 'reasoning', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:03', step_id: 1, payload: { text: '结论', iteration: 1, agent: 'obs' } },
  { id: 1, type: 'llm_usage', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:01', step_id: 1, payload: { iteration: 1, reasoning_tokens: 42 } },
  { id: 2, type: 'reasoning', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:02', step_id: 1, payload: { text: '想一下', iteration: 1 } },
  { id: 4, type: 'reasoning', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:04', step_id: undefined, payload: { text: '孤儿思考', agent: 'plan' } }, // 孤儿：无 step 骨架，保留 payload agent
  { id: 5, type: 'reasoning', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:05', step_id: 1, payload: { text: '' } }, // 空文本 → 跳过
  { id: 6, type: 'tool_call', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:06', step_id: 2, payload: { tool: 'run_shell', agent: 'act' } }, // 单片窗顺延参照
  { id: 7, type: 'text', level: 'info', session_id: 's', occurred_at: '2026-01-01T00:00:07', step_id: 2, payload: { text: '中间答复', agent: 'act' } }, // step 2 在 lastId 6 之后的下一事件
] as unknown as WireEvent[];

const deltas = {
  'reasoning:2:1': { text: '还在想…', lastSeq: 9, agent: 'act' },
} as Record<string, DeltaBucket>;

const thinkSpans = {
  'reasoning:1:1': { first: '2026-01-01T00:00:01', last: '2026-01-01T00:00:03', count: 2, lastId: 2 }, // 多片 → 终点=末片
  'reasoning:2:1': { first: '2026-01-01T00:00:04', last: '2026-01-01T00:00:05', count: 1, lastId: 6 }, // 单片 → 终点顺延到 id 7
} as Record<string, ThinkSpan>;

describe('thoughtStream 与旧 buildThoughtStream 等价', () => {
  it('同一输入（含 deltas/thinkSpans）⇒ 逐条等价', () => {
    const old = buildThoughtStream(events, steps, deltas, thinkSpans);
    const neu = thoughtStream({ events, steps, deltas, thinkSpans });
    expect(JSON.stringify(neu)).toBe(JSON.stringify(old));
  });
  it('缺省 deltas/thinkSpans 也等价', () => {
    const old = buildThoughtStream(events, steps);
    const neu = thoughtStream({ events, steps });
    expect(JSON.stringify(neu)).toBe(JSON.stringify(old));
  });
  it('输出确实非平凡：排序/归附/孤儿/活卡/token/思考窗全部在场', () => {
    const items = thoughtStream({ events, steps, deltas, thinkSpans });
    expect(items.length).toBe(4); // 2 条 step1 reasoning + 1 孤儿 + 1 活卡；空文本被跳过
    // 乱序 id 被排序：id 2（想一下）在 id 3（结论）之前。
    expect(items[0].text).toBe('想一下');
    expect(items[1].text).toBe('结论');
    for (const it of items.slice(0, 2)) {
      expect(it.agent).toBe('obs'); // 骨架 slug 优先于 payload agent
      expect(it.stepId).toBe(1);
      expect(it.thinkStart).toBe('2026-01-01T00:00:01');
      expect(it.thinkEnd).toBe('2026-01-01T00:00:03'); // 多片窗终点=末片
      expect(it.reasoningTokens).toBe(42); // llm_usage 归附
    }
    const orphan = items[2];
    expect(orphan.agent).toBe('plan'); // 孤儿保留 payload agent
    expect(orphan.stepId).toBeUndefined();
    expect(orphan.text).toBe('孤儿思考');
    const live = items[3];
    expect(live.key).toBe('live:reasoning:2:1');
    expect(live.live).toBe(true);
    expect(live.agent).toBe('act');
    expect(live.text).toBe('还在想…');
    expect(live.thinkStart).toBe('2026-01-01T00:00:04');
    expect(live.thinkEnd).toBe('2026-01-01T00:00:07'); // 单片窗顺延到 step2 的 id 7，不取 running 步收尾
    expect(live.occurredAt).toBe('2026-01-01T00:00:05'); // 有思考窗 → 取末片时刻，不碰 new Date()
  });
  it('streamAgents 转发等价且保序去重', () => {
    const items = thoughtStream({ events, steps, deltas, thinkSpans });
    const old = oldStreamAgents(buildThoughtStream(events, steps, deltas, thinkSpans));
    expect(streamAgents(items)).toEqual(old);
    expect(streamAgents(items)).toEqual(['obs', 'plan', 'act']);
  });
  it('空输入不炸（边界，非主断言）', () => {
    expect(thoughtStream({ events: [], steps: [] })).toEqual([]);
  });
});
