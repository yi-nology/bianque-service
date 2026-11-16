// buildThoughtStream 单测：reasoning 抽取与排序 / agent 归附（骨架 slug 优先）/ 空 payload 防御 /
// agent 清单去重保序。
import { describe, expect, it } from 'vitest';
import { buildThoughtStream, streamAgents } from '../runtime/projections/thought';
import type { StepView } from '../types/api';
import type { WireEvent } from '../types/domain';

function step(id: number, agent: string): StepView {
  return {
    id, agent_slug: agent, step_type: 'readonly', status: 'succeeded', error: '', report: '',
    parent_step_id: 0, seq: id, depth: 1, started_at: '', finished_at: '',
  };
}

function ev(init: Partial<WireEvent> & { id: number; type: string }): WireEvent {
  return { level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z', ...init };
}

describe('buildThoughtStream', () => {
  it('跨步骤抽取 reasoning（id 升序），agent 优先取详情骨架 slug，带轮次与时间', () => {
    const steps = [step(2, 'specialists/memory-analysis'), step(5, 'specialists/io-analysis')];
    const events: WireEvent[] = [
      ev({ id: 3, type: 'reasoning', step_id: 5, payload: { agent: 'specialists/io', text: 'IO 思考', iteration: 2 } }),
      ev({ id: 1, type: 'reasoning', step_id: 2, payload: { agent: 'specialists/mem', text: '内存思考', iteration: 1 } }),
      ev({ id: 2, type: 'tool_call', step_id: 2, payload: { tool: 'free' } }), // 非思考事件不进流
    ];
    const items = buildThoughtStream(events, steps);
    expect(items.map((i) => i.text)).toEqual(['内存思考', 'IO 思考']); // 按 id 升序
    expect(items[0].agent).toBe('specialists/memory-analysis'); // 骨架 slug 覆盖 payload agent
    expect(items[0].iteration).toBe(1);
    expect(items[1].agent).toBe('specialists/io-analysis');
  });

  it('孤儿思考（环节缺失）保留 payload agent；空文本丢弃', () => {
    const events: WireEvent[] = [
      ev({ id: 1, type: 'reasoning', step_id: 99, payload: { agent: 'specialists/x', text: '孤儿' } }),
      ev({ id: 2, type: 'reasoning', payload: { agent: 'y', text: '' } }),
      ev({ id: 3, type: 'reasoning', payload: undefined }),
    ];
    const items = buildThoughtStream(events, []);
    expect(items).toHaveLength(1);
    expect(items[0].agent).toBe('specialists/x');
  });

  it('streamAgents 保序去重', () => {
    const items = buildThoughtStream(
      [
        ev({ id: 1, type: 'reasoning', step_id: 2, payload: { agent: 'a', text: 'x' } }),
        ev({ id: 2, type: 'reasoning', step_id: 2, payload: { agent: 'a', text: 'y' } }),
        ev({ id: 3, type: 'reasoning', step_id: 5, payload: { agent: 'b', text: 'z' } }),
      ],
      [step(2, 'specialists/a'), step(5, 'specialists/b')],
    );
    expect(streamAgents(items)).toEqual(['specialists/a', 'specialists/b']);
  });
});

// 思考窗口径：reasoning 卡的耗时=同环节同轮次的分片窗口（首片→末片），不吃整步起止。
// 真机 sess-1009-g4mhfrxy：三轮 reasoning 共用一张步卡，旧口径三张全显「思考 52.0s」。
// 分片事件被 store 拦下不入 events，窗口来自 thinkSpans 记账（键 deltaKey 同源）。
describe('buildThoughtStream 思考窗与推理 token', () => {
  const span = (first: string, last: string, count: number, lastId: number) => ({ first, last, count, lastId });

  it('多片窗口取首片→末片；llm_usage 的 reasoning_tokens 归附同轮', () => {
    const items = buildThoughtStream(
      [
        ev({ id: 3, type: 'llm_usage', step_id: 7, payload: { iteration: 1, reasoning_tokens: 405 } }),
        ev({ id: 4, type: 'reasoning', step_id: 7, occurred_at: '2026-10-09T17:12:26Z', payload: { iteration: 1, text: '结论' } }),
      ],
      [step(7, 'platform/ask-ops')],
      {},
      { 'reasoning:7:1': span('2026-10-09T17:12:14Z', '2026-10-09T17:12:23Z', 20, 2) },
    );
    expect(items).toHaveLength(1);
    expect(items[0].thinkStart).toBe('2026-10-09T17:12:14Z');
    expect(items[0].thinkEnd).toBe('2026-10-09T17:12:23Z'); // 末片，而非 reasoning 快照时刻
    expect(items[0].reasoningTokens).toBe(405);
  });

  it('单片分片自身不占时长：顺延到同环节下一条事件', () => {
    const items = buildThoughtStream(
      [
        ev({ id: 2, type: 'llm_usage', step_id: 7, occurred_at: '2026-10-09T17:12:43Z', payload: { iteration: 3 } }),
        ev({ id: 3, type: 'reasoning', step_id: 7, occurred_at: '2026-10-09T17:13:05Z', payload: { iteration: 3, text: '收尾' } }),
      ],
      [step(7, 'platform/ask-ops')],
      {},
      { 'reasoning:7:3': span('2026-10-09T17:12:42Z', '2026-10-09T17:12:42Z', 1, 1) },
    );
    expect(items[0].thinkStart).toBe('2026-10-09T17:12:42Z');
    expect(items[0].thinkEnd).toBe('2026-10-09T17:12:43Z'); // 顺延到 id=2（分片本身不计时）
  });

  it('无记账（未开流/存量）不给耗时；活卡按环节收尾封口', () => {
    const bare = buildThoughtStream(
      [ev({ id: 1, type: 'reasoning', step_id: 7, payload: { iteration: 1, text: '只有快照' } })],
      [step(7, 'platform/ask-ops')],
    );
    expect(bare[0].thinkStart).toBeUndefined();
    expect(bare[0].thinkEnd).toBeUndefined();
    expect(bare[0].reasoningTokens).toBeUndefined();

    const spans = { 'reasoning:7:2': span('2026-10-09T17:12:14Z', '2026-10-09T17:12:16Z', 1, 99) };
    const bucket = { 'reasoning:7:2': { text: '在想什么', lastSeq: 3, agent: 'platform/ask-ops' } };
    const doneStep: StepView = { ...step(7, 'platform/ask-ops'), finished_at: '2026-10-09T17:12:50Z' };
    const card = buildThoughtStream([], [doneStep], bucket, spans).find((i) => i.live);
    expect(card?.thinkStart).toBe('2026-10-09T17:12:14Z');
    // 单片且无后续事件（窗口未封口）→ 回落环节收尾（mock 断流形态：权威快照永不到达）
    expect(card?.thinkEnd).toBe('2026-10-09T17:12:50Z');
    // 时钟=末片时刻，不再显示构建时的当前墙钟（否则回放会话显示"刚刚"）
    expect(card?.occurredAt).toBe('2026-10-09T17:12:16Z');

    // 窗口已封口时以窗口为准——finished_at 是秒级粒度，可能早于带微秒的首片而倒挂判空
    const closed = buildThoughtStream(
      [],
      [doneStep],
      bucket,
      { 'reasoning:7:2': span('2026-10-09T17:12:14Z', '2026-10-09T17:12:16Z', 5, 5) },
    ).find((i) => i.live);
    expect(closed?.thinkEnd).toBe('2026-10-09T17:12:16Z');

    const running = buildThoughtStream(
      [],
      [{ ...step(7, 'platform/ask-ops'), status: 'running' }],
      bucket,
      spans,
    ).find((i) => i.live);
    expect(running?.thinkEnd).toBeUndefined(); // 进行中留给组件按当前时钟算
  });
});
