// 图级事件折叠判据（批次四百二十二）。
//
// # 这族缺陷是什么
//
// 后端图执行器发四类图级事件（spec 2026-10-22 §5.7）：
// `chain_graph_started` / `chain_graph_completed` / `chain_node_var_unresolved` /
// `chain_node_retried`。前端此前**只消费 `chain_node`** ⇒ 这三类信号用户完全看不到：
//   - 「我插的变量没解析出来」⇒ 静默空串（最难查的一类缺陷）；
//   - 「图因超预算被中止」⇒ 只看到下游 skipped，误判成「分支没命中」；
//   - 「节点重试了」⇒ 只看到最终状态，中间过程无痕。
//
// ⭐ 判据要点名「哪个节点的哪个变量」——只断言「有未解析事件」的话，用户看到
// 一句「有变量没解析出来」仍不知道该改哪里。
import { describe, expect, it } from 'vitest';

import { graphRunSummary } from './graphRun';
import type { WireEvent } from '../../types/domain';

const ev = (id: number, type: string, payload: Record<string, unknown>): WireEvent =>
  ({ id, type, payload }) as unknown as WireEvent;

describe('graphRunSummary：图级事件折叠', () => {
  it('图开始/结束：节点数边数 + 执行统计 + 中止原因', () => {
    const s = graphRunSummary([
      ev(1, 'chain_graph_started', { chain: 'workflow/custom/x', node_count: 4, edge_count: 3 }),
      ev(2, 'chain_graph_completed', { executed: 3, skipped: 1, waves: 2, aborted: '' }),
    ]);
    expect(s.started).toEqual({ nodeCount: 4, edgeCount: 3 });
    expect(s.completed).toEqual({ aborted: '', executed: 3, skipped: 1, waves: 2 });
  });

  it('图被中止：aborted 原因必须带出（否则用户误判成「分支没命中」）', () => {
    const s = graphRunSummary([
      ev(1, 'chain_graph_completed', { executed: 2, skipped: 3, waves: 2, aborted: '图执行超出节点预算（5 节点）' }),
    ]);
    expect(s.completed?.aborted).toContain('节点预算');
    expect(s.completed?.skipped).toBe(3);
  });

  it('变量未解析：按节点合并 + 点名变量（同节点多次报⇒合并去重）', () => {
    const s = graphRunSummary([
      ev(1, 'chain_node_var_unresolved', { node_id: 'n2', vars: ['n1.output.evidence'] }),
      ev(2, 'chain_node_var_unresolved', { node_id: 'n2', vars: ['n1.output.evidence', 'sys.now'] }),
      ev(3, 'chain_node_var_unresolved', { node_id: 'n3', vars: ['n2.output.summary'] }),
    ]);
    expect(s.unresolved).toHaveLength(2);
    const n2 = s.unresolved.find((u) => u.nodeId === 'n2');
    expect(n2?.vars).toEqual(['n1.output.evidence', 'sys.now']);
    expect(s.unresolved.find((u) => u.nodeId === 'n3')?.vars).toEqual(['n2.output.summary']);
  });

  it('节点重试：逐条保留（每次重试都是过程痕迹）', () => {
    const s = graphRunSummary([
      ev(1, 'chain_node_retried', { node_id: 'n1', attempt: 1, max_attempts: 3 }),
      ev(2, 'chain_node_retried', { node_id: 'n1', attempt: 2, max_attempts: 3 }),
    ]);
    expect(s.retried).toHaveLength(2);
    expect(s.retried[0]).toEqual({ nodeId: 'n1', attempt: 1, maxAttempts: 3 });
    expect(s.retried[1].attempt).toBe(2);
  });

  it('无关事件不误入（chain_node 是节点面，不属图级概览）', () => {
    const s = graphRunSummary([
      ev(1, 'chain_node', { path: 'n1', status: 'succeeded' }),
      ev(2, 'session_started', { input: 'x' }),
    ]);
    expect(s.started).toBeNull();
    expect(s.completed).toBeNull();
    expect(s.unresolved).toEqual([]);
    expect(s.retried).toEqual([]);
  });

  it('载荷残缺时降级为「无信息」而不是崩（事件面不保证字段齐全）', () => {
    const s = graphRunSummary([
      ev(1, 'chain_graph_started', {}),
      ev(2, 'chain_node_var_unresolved', { node_id: 'n1' }),
      ev(3, 'chain_node_retried', {}),
    ]);
    expect(s.started).toEqual({ nodeCount: 0, edgeCount: 0 });
    expect(s.unresolved).toEqual([{ nodeId: 'n1', vars: [] }]);
    expect(s.retried).toEqual([]);
  });
});
