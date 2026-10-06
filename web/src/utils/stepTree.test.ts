// buildStepTree 单测：parent_step_id 嵌套 / 孤儿提升为根 / 观测与用量按 step_id 归附。
import { describe, expect, it } from 'vitest';
import { buildStepTree } from './stepTree';
import type { StepView } from '../types/api';
import type { WireEvent } from '../types/domain';

function step(id: number, parent: number, seq: number, agent = 'specialists/diag'): StepView {
  return {
    id, agent_slug: agent, step_type: 'diagnose', status: 'succeeded', error: '', report: '',
    parent_step_id: parent, seq, depth: parent > 0 ? 2 : 1, started_at: '', finished_at: '',
  };
}

function ev(init: Partial<WireEvent> & { id: number; type: string }): WireEvent {
  return { level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z', ...init };
}

describe('buildStepTree', () => {
  it('按 parent_step_id 嵌套：诊断父环节挂 4 路并行子环节，观测/用量各自归附', () => {
    const steps = [step(1, 0, 1, 'workflow/fault-diagnosis'), step(2, 1, 1), step(3, 1, 2), step(4, 0, 5)];
    const events: WireEvent[] = [
      ev({ id: 1, type: 'tool_call', step_id: 2, payload: { agent: 's', tool: 'free', args: '' } }),
      ev({ id: 2, type: 'llm_usage', step_id: 3, payload: { agent: 's', prompt_tokens: 500, completion_tokens: 100 } }),
    ];
    const roots = buildStepTree(steps, events);
    expect(roots.map((r) => r.node.step.id)).toEqual([1, 4]); // 孤儿父=0 的 4 号也是根
    const diag = roots[0];
    expect(diag.children.map((c) => c.node.step.id)).toEqual([2, 3]);
    expect(diag.node.observations).toHaveLength(0);
    expect(diag.children[0].node.observations[0].type).toBe('tool-call');
    expect(diag.children[1].node.usage).toEqual({ prompt: 500, completion: 100, calls: 1 });
  });

  it('父环节缺失（详情/事件不一致）的孤儿提升为根，不丢数据', () => {
    const steps = [step(9, 999, 1)]; // 父 999 不存在
    const roots = buildStepTree(steps, []);
    expect(roots).toHaveLength(1);
    expect(roots[0].node.step.id).toBe(9);
  });

  it('steps 按 seq 排序建树；无 step_id 的观测不进树', () => {
    const steps = [step(2, 0, 2), step(1, 0, 1)];
    const events: WireEvent[] = [
      ev({ id: 1, type: 'reasoning', payload: { agent: 'x', text: '无归属' } }),
      ev({ id: 2, type: 'tool_call', step_id: 1, payload: { agent: 'x', tool: 't', args: '' } }),
    ];
    const roots = buildStepTree(steps, events);
    expect(roots.map((r) => r.node.step.id)).toEqual([1, 2]);
    expect(roots[0].node.observations).toHaveLength(1);
    expect(roots[1].node.observations).toHaveLength(0);
  });
});
