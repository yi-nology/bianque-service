// 图入口规则 + case 汇入规则判据（批次四百三十一，用户拍板方案 B + 规则化）。
//
// 本文件是 Go 侧 internal/agents/graph_v3.go 的**逐字镜像**：
//   · 入口规则改判：允许多个无入边节点（= 并行起跑），牙口从「入口必须唯一」
//     换成「**每个节点都必须从某个入口可达**」；
//   · 新增「不同 case 的出边不得汇入同一节点」（AND 汇聚死等的根因）。
//
// ⭐ 文案**逐字**钉住（Go 侧 graph_v3_test.go 断言同一串）⇒ 两侧漂移时必有
// 一侧红（先例：deadedge.test.ts 的跨语言对拍）。
import { describe, expect, it } from 'vitest';

import { validateGraph } from './index';
import type { GraphEdgeVM, GraphNodeVM } from './index';

// agent 节点必须带 agent + instruction（否则会撞节点字段校验，与被测规则无关）。
function node(id: string, type: string, extra: Partial<GraphNodeVM> = {}): GraphNodeVM {
  const base: Partial<GraphNodeVM> =
    type === 'agent' ? { agent: 'specialists/x', instruction: '干活' } : {};
  return { id, type, ...base, ...extra };
}

// 与 Go 侧 validGraph() 同构的合法图（单入口 + 扇出 + 汇聚）：
//
//	n1(agent,入口) ─┬─→ n2(tool) ──────┐
//	                └─→ n3(condition) ─┴─→ n4(approval) ─→ n5(notify)
function validGraph(): { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] } {
  return {
    nodes: [
      node('n1', 'agent'),
      node('n2', 'tool', { tool: 'ask-ops.get_performance_snapshot' }),
      {
        id: 'n3',
        type: 'condition',
        cases: [
          { id: 'low', when: { field: 'n1.output.confidence', op: 'eq', value: 'low' } },
          { id: 'default' },
        ],
      },
      node('n4', 'approval', { prompt: '是否继续？' }),
      node('n5', 'notify', { message: '完成' }),
    ],
    edges: [
      { from: 'n1', to: 'n2' },
      { from: 'n1', to: 'n3' },
      { from: 'n3', port: 'low', to: 'n4' },
      { from: 'n3', port: 'default', to: 'n5' },
      { from: 'n2', to: 'n4' },
      { from: 'n4', to: 'n5' },
    ],
  };
}

describe('validateGraph：入口规则改判（批次四百三十一）', () => {
  it('多入口合法（并行起跑）：不报错', () => {
    const { nodes, edges } = validGraph();
    nodes.push(node('n6', 'notify', { message: '另一个起点' }));
    expect(validateGraph(nodes, edges)).toEqual([]);
  });

  it('牙口未削弱：孤立分支（不被任何入口覆盖）仍报不可达', () => {
    const { nodes, edges } = validGraph();
    nodes.push(node('n7', 'notify', { message: '环岛 a' }), node('n8', 'notify', { message: '环岛 b' }));
    edges.push({ from: 'n7', to: 'n8' }, { from: 'n8', to: 'n7' });
    const probs = validateGraph(nodes, edges);
    expect(probs.some((p) => p.includes('不可达'))).toBe(true);
  });

  it('无入口仍报（至少要有一个无入边的节点）', () => {
    // 一个自环图：无入口 ⇒ 报「无入口」+「环」；这里只断言「无入口」这条在。
    const probs = validateGraph(
      [node('n1', 'notify', { message: 'x' }), node('n2', 'notify', { message: 'y' })],
      [{ from: 'n1', to: 'n2' }, { from: 'n2', to: 'n1' }],
    );
    expect(probs.some((p) => p.includes('图无入口节点'))).toBe(true);
  });
});

describe('validateGraph：不同 case 不得汇入同一节点（Go 侧 validateGraphCaseMerge 镜像）', () => {
  it('两个 case 汇入同一下游：报 AND 汇聚死等（文案逐字）', () => {
    const { nodes, edges } = validGraph();
    // 把 default case 的出边改指 n4 ⇒ low 与 default 两个 case 汇入同一节点。
    const i = edges.findIndex((e) => e.from === 'n3' && e.port === 'default');
    edges[i] = { from: 'n3', port: 'default', to: 'n4' };
    const probs = validateGraph(nodes, edges);
    expect(probs).toEqual([
      'edges[2](n3→n4): 不同 case 的出边汇入同一节点 n4（激活组 n3/default 与 n3/low）——' +
        'AND 汇聚要求全部入边激活，而未命中的 case 的出边永不激活 ⇒ 该节点永远等不齐' +
        '（静默截断）；请让每个 case 指向各自的下游',
    ]);
  });

  it('同一 case 的多条出边指同一下游：放行（同一激活组一起激活，不是缺陷）', () => {
    const { nodes, edges } = validGraph();
    edges.push({ from: 'n3', port: 'low', to: 'n4' });
    expect(validateGraph(nodes, edges)).toEqual([]);
  });

  it('不同 condition 的 case 汇入同一下游：报（两个 condition 各自只命中一个 case）', () => {
    const { nodes, edges } = validGraph();
    nodes.push({
      id: 'n6',
      type: 'condition',
      cases: [
        { id: 'low', when: { field: 'n1.output.confidence', op: 'eq', value: 'low' } },
        { id: 'default' },
      ],
    });
    edges.push({ from: 'n1', to: 'n6' }, { from: 'n6', port: 'low', to: 'n4' });
    const probs = validateGraph(nodes, edges);
    expect(probs.some((p) => p.includes('不同 case 的出边汇入同一节点'))).toBe(true);
  });

  it('每个 case 指向各自下游：放行（防规则变成「永远报」）', () => {
    const { nodes, edges } = validGraph();
    expect(validateGraph(nodes, edges)).toEqual([]);
  });
});
