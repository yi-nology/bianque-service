// 图模型 case 改名/删除算子判据（批次四百三十六）。
//
// ⭐ 为什么这两条必须有：condition 的分支表达在**边上**（edge.port 指向 case id）⇒
// 改/删 case 而不动边 ⇒ 端口悬空 ⇒ 服务端校验报「出边端口 %q 未命中任何 case」⇒
// **用户改个名字就存不进去**（「改不动」比「改错」更难察觉：红字指向端口，
// 用户看不出是自己刚改的名字）。
import { describe, expect, it } from 'vitest';

import { removeGraphCase, renameGraphCase } from './graphOps';
import type { GraphEdgeVM, GraphNodeVM } from './types';

function cond(id: string, caseIds: string[]): GraphNodeVM {
  return {
    id,
    type: 'condition',
    cases: caseIds.map((c) => ({ id: c, when: { field: 'n1.output.confidence', op: 'eq', value: 'low' } })),
  };
}

function nodesAndEdges(): { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] } {
  return {
    nodes: [cond('n1', ['low', 'default']), { id: 'n2', type: 'agent', agent: 'specialists/x', instruction: '干活' }],
    edges: [
      { from: 'n1', port: 'low', to: 'n2' },
      { from: 'n1', port: 'default', to: 'n2' },
    ],
  };
}

describe('renameGraphCase：改 case id 联动边端口', () => {
  it('改名后指向该 case 的边端口同步改', () => {
    const { nodes, edges } = nodesAndEdges();
    const res = renameGraphCase(nodes, edges, 'n1', 'low', 'critical');
    expect(res.ok).toBe(true);
    expect(nodes[0].cases?.map((c) => c.id)).toEqual(['critical', 'default']);
    // ⭐ 关键断言：边的端口跟着改了（不改则悬空 ⇒ 保存被拒）。
    expect(edges.map((e) => e.port)).toEqual(['critical', 'default']);
  });

  it('同名（同值）视为无操作', () => {
    const { nodes, edges } = nodesAndEdges();
    expect(renameGraphCase(nodes, edges, 'n1', 'low', 'low').ok).toBe(true);
    expect(edges.map((e) => e.port)).toEqual(['low', 'default']);
  });

  it('空 id 拒绝（失败不改数据）', () => {
    const { nodes, edges } = nodesAndEdges();
    const res = renameGraphCase(nodes, edges, 'n1', 'low', '');
    expect(res.ok).toBe(false);
    expect(res.reason).toBeTruthy();
    // ⭐ 失败时**不写半截**（半截写入比拒绝更坏）。
    expect(edges.map((e) => e.port)).toEqual(['low', 'default']);
    expect(nodes[0].cases?.map((c) => c.id)).toEqual(['low', 'default']);
  });

  it('新 id 与别的 case 撞名 ⇒ 拒绝', () => {
    const { nodes, edges } = nodesAndEdges();
    const res = renameGraphCase(nodes, edges, 'n1', 'low', 'default');
    expect(res.ok).toBe(false);
    expect(edges.map((e) => e.port)).toEqual(['low', 'default']);
  });

  it('节点不存在 ⇒ 拒绝', () => {
    const { nodes, edges } = nodesAndEdges();
    expect(renameGraphCase(nodes, edges, 'nX', 'low', 'x').ok).toBe(false);
  });
});

describe('removeGraphCase：删 case 连带摘边', () => {
  it('删 case 后指向它的边被摘掉（不留悬空端口）', () => {
    const { nodes, edges } = nodesAndEdges();
    const res = removeGraphCase(nodes, edges, 'n1', 'low');
    expect(res.ok).toBe(true);
    expect(nodes[0].cases?.map((c) => c.id)).toEqual(['default']);
    // ⭐ 只剩 default 那条边（low 的边被摘）。
    expect(edges).toHaveLength(1);
    expect(edges[0].port).toBe('default');
  });

  it('default case 不可删（服务端要求必有兜底分支）', () => {
    const { nodes, edges } = nodesAndEdges();
    const res = removeGraphCase(nodes, edges, 'n1', 'default');
    expect(res.ok).toBe(false);
    expect(res.reason).toContain('default');
    // ⭐ 拒绝时**不删任何边**。
    expect(edges).toHaveLength(2);
    expect(nodes[0].cases).toHaveLength(2);
  });

  it('不存在的 case ⇒ 拒绝', () => {
    const { nodes, edges } = nodesAndEdges();
    expect(removeGraphCase(nodes, edges, 'n1', 'nope').ok).toBe(false);
    expect(edges).toHaveLength(2);
  });
});

describe('case id 草稿的取值语义（UI 层回归）', () => {
  // ⭐ 取值写��是 `caseDrafts[c.id] ?? c.id` ⇒ **空串不是 null** ⇒ 若改名后把草稿
  // 置成空串，输入框会显示空（用户刚改完的名字不见了）。
  // ⇒ 提交后必须**删除**该 key（不是置空串）。
  // 这条判据把「取值方式」与「清理方式」绑在一起，防止两者各改一半。
  it('空串草稿会被取到（故提交后必须删 key）', () => {
    const drafts: Record<string, string> = { low: '' };
    // 复刻 UI 的取值表达式：空串会被取到（不是回落到 c.id）。
    const shown = drafts['low'] ?? 'low';
    expect(shown).toBe('');
    // ⇒ 清理方式必须是 delete（delete 后取值回落到 case id）。
    const next = { ...drafts };
    delete next['low'];
    expect(next['low'] ?? 'low').toBe('low');
  });
});
