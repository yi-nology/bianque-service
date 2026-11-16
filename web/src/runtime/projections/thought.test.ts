// 金标准等价性测试（批次五百五十六 P3-b task-4b）：钉住「thought 投影实现体搬迁
// + deltaKey 迁移 + 可注入时钟」⇔ 搬迁前行为。
//
// 为什么不是「新旧实现对比」：实现体已搬进本目录，旧壳 utils/thoughtStream.ts 已于
// 批次 592 删除 ⇒ 「旧实现」不再存在，逐条对比无从谈起。判据改为**冻结输出快照**：
// thought.golden.json 由**搬迁前**的旧实现（utils/thoughtStream.ts）对下方夹具生成
// （fake timers 冻结 new Date()，快照里 frozenNow 留痕），一次性固化；任何输出差异
// 都判红——这就是「行为等价」在搬迁后的可执行形态。
// ⚠️ 改本文件实现或夹具 ⇒ 快照必须人工复核后更新（差异即回归，不得静默刷新）。
import { describe, expect, it } from 'vitest';
import { buildThoughtStream, streamAgents, thoughtStream } from './thought';
import golden from './thought.golden.json';
import type { DeltaBucket, ThinkSpan } from './thought';
import type { StepView } from '../../types/api';
import type { WireEvent } from '../../types/domain';

const FROZEN_NOW = golden.frozenNow; // '2026-06-01T08:00:00.000Z'，与快照同刻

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
  'reasoning:9:0': { text: '无窗活卡', lastSeq: 3, agent: 'solo' }, // 无思考窗 → occurredAt 走 now() 回落
} as Record<string, DeltaBucket>;

const thinkSpans = {
  'reasoning:1:1': { first: '2026-01-01T00:00:01', last: '2026-01-01T00:00:03', count: 2, lastId: 2 }, // 多片 → 终点=末片
  'reasoning:2:1': { first: '2026-01-01T00:00:04', last: '2026-01-01T00:00:05', count: 1, lastId: 6 }, // 单片 → 终点顺延到 id 7
} as Record<string, ThinkSpan>;

describe('buildThoughtStream 输出等价（对照搬迁前金标准）', () => {
  it('同一输入 + 冻结 now ⇒ 与搬迁前快照逐字等价', () => {
    const items = buildThoughtStream(events, steps, deltas, thinkSpans, () => new Date(FROZEN_NOW));
    expect(items).toEqual(golden.items);
    expect(JSON.stringify(items)).toBe(JSON.stringify(golden.items)); // 键序/undefined 也不漂移
  });
  it('streamAgents 与快照等价', () => {
    const items = buildThoughtStream(events, steps, deltas, thinkSpans, () => new Date(FROZEN_NOW));
    expect(streamAgents(items)).toEqual(golden.agents);
  });
  it('输出确实非平凡：排序/归附/孤儿/活卡/token/思考窗/无窗回落全部在场', () => {
    const items = buildThoughtStream(events, steps, deltas, thinkSpans, () => new Date(FROZEN_NOW));
    expect(items.length).toBe(5); // 2 条 step1 reasoning + 1 孤儿 + 2 活卡；空文本被跳过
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
    expect(live.occurredAt).toBe('2026-01-01T00:00:05'); // 有思考窗 → 取末片时刻，不碰 now()
    const bare = items[4];
    expect(bare.key).toBe('live:reasoning:9:0');
    expect(bare.occurredAt).toBe(FROZEN_NOW); // 无思考窗 → now() 回落，时钟可冻结
    expect(bare.agent).toBe('solo'); // step 9 无骨架 → bucket agent
  });
  it('now 注入真实生效：换刻 ⇒ 无窗活卡 occurredAt 跟着变', () => {
    const items = buildThoughtStream(events, steps, deltas, thinkSpans, () => new Date('2027-01-01T00:00:00.000Z'));
    const bare = items.find((i) => i.key === 'live:reasoning:9:0');
    expect(bare?.occurredAt).toBe('2027-01-01T00:00:00.000Z');
  });
  it('缺省 now 等价旧 new Date()：无窗活卡回落到当前时刻（行为等价，只验形态）', () => {
    const items = buildThoughtStream(events, steps, deltas, thinkSpans);
    const bare = items.find((i) => i.key === 'live:reasoning:9:0');
    expect(bare?.live).toBe(true);
    expect(Number.isNaN(Date.parse(bare?.occurredAt ?? ''))).toBe(false); // 合法 ISO 即等价形态
  });
  it('thoughtStream 输入对象门面与直调一致', () => {
    const a = thoughtStream({ events, steps, deltas, thinkSpans, now: () => new Date(FROZEN_NOW) });
    expect(JSON.stringify(a)).toBe(JSON.stringify(golden.items));
  });
  it('空输入不炸（边界，非主断言）', () => {
    expect(buildThoughtStream([], [])).toEqual([]);
  });
});
