// buildRounds 单测：轮次分组（iteration 权威 + 本地推断回退）/ 工具配对 / 执行事件透传 /
// groupByAgent 切分（并行专家合并流的前提）。
import { describe, expect, it } from 'vitest';
import { buildRounds, groupByAgent } from '../runtime/projections/observationRounds';
import type { ObservationVM } from '../types/domain';

describe('buildRounds', () => {
  it('按后端 iteration 分轮：思考→工具→答复同轮，用量按轮归附', () => {
    const items: ObservationVM[] = [
      { type: 'thought', agent: 'a', text: '先看内存', iteration: 1 },
      { type: 'tool-call', agent: 'a', tool: 'free', args: '{}', iteration: 1, callId: 't1' },
      { type: 'tool-result', agent: 'a', tool: 'free', output: 'ok', callId: 't1', latencyMs: 42 },
      { type: 'thought', agent: 'a', text: '再看 IO', iteration: 2 },
      { type: 'reply', agent: 'a', text: '结论', iteration: 2 },
    ];
    const { rounds, others } = buildRounds(items, {
      1: { prompt: 100, completion: 10, calls: 1 },
      2: { prompt: 200, completion: 20, calls: 1 },
    });
    expect(others).toHaveLength(0);
    expect(rounds).toHaveLength(2);
    expect(rounds[0]).toMatchObject({
      iteration: 1,
      thought: '先看内存',
      usage: { prompt: 100, completion: 10, calls: 1 },
    });
    expect(rounds[0].calls).toEqual([{ tool: 'free', args: '{}', output: 'ok', latencyMs: 42, callId: 't1' }]);
    expect(rounds[1].reply).toBe('结论');
  });

  it('缺 iteration（老事件）时本地推断轮次：工具返回收口后进下一轮', () => {
    const items: ObservationVM[] = [
      { type: 'tool-call', agent: 'a', tool: 'ps', args: '' },
      { type: 'tool-result', agent: 'a', tool: 'ps', output: 'p1' },
      { type: 'thought', agent: 'a', text: '思考二' },
    ];
    const { rounds } = buildRounds(items);
    expect(rounds).toHaveLength(2);
    expect(rounds[0].calls[0].output).toBe('p1');
    expect(rounds[1].thought).toBe('思考二');
  });

  it('tool_result 按 call_id 回填到正确轮次（跨轮声明场景）', () => {
    const items: ObservationVM[] = [
      { type: 'tool-call', agent: 'a', tool: 'ps', args: '', callId: 't1' },
      { type: 'thought', agent: 'a', text: '下一轮思考', iteration: 2 },
      { type: 'tool-result', agent: 'a', tool: 'ps', output: 'late', callId: 't1' },
    ];
    const { rounds } = buildRounds(items);
    expect(rounds[0].calls[0].output).toBe('late');
    expect(rounds[1].thought).toBe('下一轮思考');
  });

  it('执行器观测透传 others；孤儿 tool_result 单独成轮不丢数据', () => {
    const items: ObservationVM[] = [
      { type: 'execution', seq: 1, cmd: 'systemctl restart nginx', output: '', error: '' },
      { type: 'tool-result', agent: 'a', tool: 'free', output: 'orphan' },
    ];
    const { rounds, others } = buildRounds(items);
    expect(others).toHaveLength(1);
    expect(rounds).toHaveLength(1);
    expect(rounds[0].calls[0].output).toBe('orphan');
  });
});

describe('groupByAgent', () => {
  it('按 agent 保序切分：交错流各自聚合，执行器事件归 executor 桶', () => {
    const items: ObservationVM[] = [
      { type: 'thought', agent: 'specialists/a', text: 'a1', iteration: 1 },
      { type: 'thought', agent: 'specialists/b', text: 'b1', iteration: 1 },
      { type: 'tool-call', agent: 'specialists/a', tool: 'free', args: '' },
      { type: 'thought', agent: 'specialists/a', text: 'a2', iteration: 2 },
      { type: 'execution', seq: 1, cmd: 'ls', output: '', error: '' },
    ];
    const groups = groupByAgent(items);
    expect(groups.map((g) => g.agent)).toEqual(['specialists/a', 'specialists/b', 'executor']);
    expect(groups[0].items).toHaveLength(3);
    expect(groups[1].items.map((o) => (o as { text: string }).text)).toEqual(['b1']);
  });

  it('agent 缺省落 agent 桶；空流返回空', () => {
    expect(groupByAgent([{ type: 'thought', agent: '', text: 'x' }]).map((g) => g.agent)).toEqual(['agent']);
    expect(groupByAgent([])).toEqual([]);
  });
});
