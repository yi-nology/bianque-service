// 图运行态折叠（批621 从已删的 chainRuntime 迁入）：node_id 寻址 + case id 原样保留。
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { graphRunStates } from './ChainTopologyDrawer';
import type { WireEvent } from '../../types/domain';

const ev = (id: number, payload: Record<string, unknown>): WireEvent =>
  ({ id, type: 'chain_node', payload }) as unknown as WireEvent;

describe('graphRunStates', () => {
  it('node_id 寻址：事件折叠成节点状态', () => {
    const states = graphRunStates([
      ev(1, { node_id: 'n1', status: 'running' }),
      ev(2, { node_id: 'n1', status: 'succeeded' }),
    ]);
    expect(states.n1?.status).toBe('succeeded'); // 后者覆盖前者
    expect(states.n1?.at).toBe(2);
  });

  it('condition 命中的 case id 原样保留（此前只认 then/else ⇒ 被静默丢弃）', () => {
    const states = graphRunStates([
      ev(1, { node_id: 'n1', node_type: 'condition', status: 'succeeded', branch: 'low' }),
    ]);
    expect(states.n1?.branch).toBe('low');
  });

  it('缺 node_id 的旧事件回落 path（事件兼容面，非模型面）', () => {
    const states = graphRunStates([ev(1, { path: 'n9', status: 'failed' })]);
    expect(states.n9?.status).toBe('failed');
  });

  it('无 branch 的事件不产生 branch 字段（不猜）', () => {
    const states = graphRunStates([ev(1, { node_id: 'n1', status: 'succeeded' })]);
    expect(states.n1?.branch).toBeUndefined();
  });
});
