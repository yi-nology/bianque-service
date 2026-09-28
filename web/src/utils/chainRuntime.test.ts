// 链运行时状态折叠器单测：同 path 后事件覆盖前事件 / branch 与审批单随最新事件携带 /
// 非法载荷忽略 / 链会话识别。
import { describe, expect, it } from 'vitest';
import { chainRunStates, chainSlugOf, flattenChainPaths } from './chainRuntime';
import type { WireEvent } from '../types/domain';

function ev(id: number, type: string, payload?: Record<string, unknown>): WireEvent {
  return { id, type: type as WireEvent['type'], level: 'info', session_id: 's', payload, occurred_at: '' };
}

describe('chainRunStates', () => {
  it('同 path 按 id 折叠取最新；running→succeeded→… 生命周期单调呈现', () => {
    const states = chainRunStates([
      ev(1, 'chain_node', { chain: 'workflow/custom/x', path: '0', node_type: 'agent', status: 'running' }),
      ev(2, 'chain_node', { path: '0', node_type: 'agent', status: 'succeeded' }),
      ev(3, 'chain_node', { path: '1', node_type: 'approval', status: 'waiting', approval_id: 'ap-9' }),
    ]);
    expect(states['0']).toMatchObject({ status: 'succeeded', at: 2 });
    expect(states['1']).toMatchObject({ status: 'waiting', approvalId: 'ap-9', at: 3 });
  });

  it('condition 命中分支随事件携带；乱序事件按 id 不按位置', () => {
    const states = chainRunStates([
      ev(9, 'chain_node', { path: '2', node_type: 'condition', status: 'succeeded', branch: 'then' }),
      ev(4, 'chain_node', { path: '2', node_type: 'condition', status: 'running' }),
    ]);
    expect(states['2']).toMatchObject({ status: 'succeeded', branch: 'then', at: 9 });
  });

  it('缺 path/status 的载荷忽略；非 chain_node 事件不参与', () => {
    const states = chainRunStates([
      ev(1, 'chain_node', { path: '0' }),
      ev(2, 'chain_node', { status: 'succeeded' }),
      ev(3, 'step_finished', { path: '0', status: 'succeeded' }),
      ev(4, 'chain_node', { path: '0', node_type: 'agent', status: 'succeeded' }),
    ]);
    expect(Object.keys(states)).toEqual(['0']);
    expect(states['0'].status).toBe('succeeded');
  });

  it('闸门裁决覆盖等待；skip 留痕直达终态', () => {
    const states = chainRunStates([
      ev(1, 'chain_node', { path: '1', node_type: 'approval', status: 'waiting', approval_id: 'a' }),
      ev(2, 'chain_node', { path: '1', node_type: 'approval', status: 'rejected' }),
      ev(3, 'chain_node', { path: '2/then/0', node_type: 'notify', status: 'skipped' }),
    ]);
    expect(states['1'].status).toBe('rejected');
    expect(states['2/then/0'].status).toBe('skipped');
  });
});

describe('chainSlugOf', () => {
  it('仅 entry=chain 且绑定 workflow/ slug 可展示（平台硬编码编排链无结构定义，不放宽）', () => {
    expect(chainSlugOf({ entry: 'chain', pinned_expert: 'workflow/custom/x' })).toBe('workflow/custom/x');
    expect(chainSlugOf({ entry: 'chain', pinned_expert: '' })).toBeNull();
    expect(chainSlugOf({ entry: 'chain', pinned_expert: 'specialists/io-analysis' })).toBeNull();
    expect(chainSlugOf({ entry: 'incident', pinned_expert: 'workflow/fault-diagnosis' })).toBeNull();
    expect(chainSlugOf({})).toBeNull();
  });
});

describe('flattenChainPaths 路径与引擎逐字对齐', () => {
  it('主干/then/else/parallel 四形路径全对齐（含嵌套）', () => {
    const spec: ChainSpecVM = {
      slug: 'x', name: 'x', description: '',
      steps: [
        { type: 'agent', agent: 'workflow/a', instruction: 'i' },
        { type: 'condition', when: { field: 'confidence', op: 'eq', value: 'low' },
          then: [{ type: 'agent', agent: 'workflow/b', instruction: 'i' }, { type: 'tool', tool: 'sysprobe.x' }],
          else: [{ type: 'notify', message: 'm' }] },
        { type: 'parallel', branches: [
          { name: 'p0', steps: [{ type: 'agent', agent: 'workflow/c', instruction: 'i' }] },
          { name: 'p1', steps: [{ type: 'tool', tool: 'sysprobe.y' }] },
        ] },
      ],
    };
    const paths = flattenChainPaths(spec).map((n) => n.path);
    expect(paths).toEqual(['0', '1', '1/then/0', '1/then/1', '1/else/0', '2', '2/branch/0/0', '2/branch/1/0']);
    const labels = flattenChainPaths(spec).map((n) => n.label);
    expect(labels[2]).toBe('workflow/b');
    expect(labels[4]).toBe('通知');
  });
});
import type { ChainSpecVM } from './chainGraph';
