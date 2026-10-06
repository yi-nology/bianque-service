// buildThoughtStream 单测：reasoning 抽取与排序 / agent 归附（骨架 slug 优先）/ 空 payload 防御 /
// agent 清单去重保序。
import { describe, expect, it } from 'vitest';
import { buildThoughtStream, streamAgents } from './thoughtStream';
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
