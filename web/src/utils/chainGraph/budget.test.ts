// 图预算判据（批次四百二十）——Go 侧 graph_budget_test.go 的**逐字镜像**。
//
// # 背景
//
// 图模型有两套预算：**节点数**与**层数（拓扑深度）**。此前：
//
//	校验期：节点数写死 GraphNodeMax=20；层数**完全没有检查**。
//	执行期：节点数读 conf chain.max_graph_nodes（缺省 64）；层数读 conf
//	        chain.max_graph_depth（缺省 16）。
//
// ⇒ 「配大了对保存面无效 / 配小了保存全绿运行腰斩 / 层数这条真正会腰斩的限制
// 保存期完全隐形」。现在校验期与执行期**共用同一份预算**。
import { describe, expect, it } from 'vitest';

import { GRAPH_DEPTH_MAX, GRAPH_NODE_MAX, validateGraph } from './index';
import type { GraphEdgeVM, GraphNodeVM } from './index';

function node(id: string, type = 'agent'): GraphNodeVM {
  return { id, type, agent: 'specialists/x', instruction: '干活' };
}

/** 链式 n 个节点（深度 = n）。 */
function chain(n: number): { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] } {
  const nodes: GraphNodeVM[] = [];
  const edges: GraphEdgeVM[] = [];
  for (let i = 1; i <= n; i++) nodes.push(node(`n${i}`));
  for (let i = 1; i < n; i++) edges.push({ from: `n${i}`, to: `n${i + 1}` });
  return { nodes, edges };
}

describe('validateGraph：预算（节点数 + 层数）', () => {
  it('层数超上限：报「图层数（最长路径）N 超上限 M」', () => {
    // 20 层链式图：节点数 20 = 上限（放行），层数 20 > 16 ⇒ 只报层数。
    const { nodes, edges } = chain(20);
    const probs = validateGraph(nodes, edges);
    expect(probs).toContain(`图层数（最长路径）20 超上限 ${GRAPH_DEPTH_MAX}`);
    // 节点数未超（20 = 上限，不报）。
    expect(probs.some((p) => p.includes('节点总数'))).toBe(false);
  });

  it('层数在上限内：不报层数问题', () => {
    const { nodes, edges } = chain(3);
    const probs = validateGraph(nodes, edges);
    expect(probs.some((p) => p.includes('图层数'))).toBe(false);
  });

  it('层数按最长路径算（菱形 4 节点 = 3 层，不是 4）', () => {
    const nodes = [node('n1'), node('n2'), node('n3'), node('n4')];
    const edges: GraphEdgeVM[] = [
      { from: 'n1', to: 'n2' },
      { from: 'n1', to: 'n3' },
      { from: 'n2', to: 'n4' },
      { from: 'n3', to: 'n4' },
    ];
    // 3 层 < 16 ⇒ 不报层数问题。
    expect(validateGraph(nodes, edges).some((p) => p.includes('图层数'))).toBe(false);
  });

  it('节点数超上限：报「节点总数 N 超上限 M」', () => {
    const { nodes, edges } = chain(GRAPH_NODE_MAX + 1);
    const probs = validateGraph(nodes, edges);
    expect(probs).toContain(`节点总数 ${GRAPH_NODE_MAX + 1} 超上限 ${GRAPH_NODE_MAX}`);
  });

  it('节点数与层数上限常量与 Go 侧一致（20 / 16）', () => {
    // Go: agents.GraphNodeMax=20 / agents.GraphDepthMax=16（internal/agents/graph_v3.go）
    expect(GRAPH_NODE_MAX).toBe(20);
    expect(GRAPH_DEPTH_MAX).toBe(16);
  });

  // ⭐ 跨语言对拍：20 节点链式图的完整问题清单，Go 侧（internal/agents/graph_budget_test.go
  // 同一张图）产出的是同一条文案——逐字比对，防止两侧漂移。
  it('跨语言对拍：层数超限文案逐字等于 Go 侧产出', () => {
    const { nodes, edges } = chain(20);
    const probs = validateGraph(nodes, edges);
    // Go 侧同一张图产出：图层数（最长路径）20 超上限 16
    expect(probs).toEqual(['图层数（最长路径）20 超上限 16']);
  });
});
