// 图模型**图级事件**折叠（批次四百二十二）。
//
// # 为什么需要
//
// 后端图执行器发四类图级事件（spec 2026-10-22 §5.7）：
//
//	chain_graph_started        图开始执行（节点数/边数）
//	chain_graph_completed      图执行完成（含 aborted：被预算/终止中止的原因）
//	chain_node_var_unresolved  节点模板引用了**没解析出来**的变量
//	chain_node_retried         节点级重试发生（瞬态错误）
//
// 前端此前**只消费 `chain_node`** ⇒ 这三类信号**用户完全看不到**：
//   - 「我插的变量没解析出来」⇒ 静默空串，用户不知道模板写错了；
//   - 「图因为超预算被中止」⇒ 只看到下游节点 skipped，误判成「分支没命中」；
//   - 「节点重试了」⇒ 只看到最终状态，中间过程无痕。
//
// ⭐ 变量未解析这一条尤其关键：它是**模板写错**的唯一显式信号（不静默），
// 与批次四百二十一「变量键表单源化」天然配套——键表对齐后仍解析不到，
// 用户能立刻看到是哪个节点的哪个变量。
import type { WireEvent } from '../../types/domain';

/** 图开始事件的摘要。 */
export interface GraphStartedInfo {
  nodeCount: number;
  edgeCount: number;
}

/** 图结束事件的摘要。 */
export interface GraphCompletedInfo {
  /** aborted 非空 = 图被中止（预算耗尽 / terminate 策略 / 编排取消）。 */
  aborted: string;
  /** 实际执行的节点数。 */
  executed: number;
  /** 被跳过（未命中分支/预算耗尽）的节点数。 */
  skipped: number;
  /** 波次（层）数。 */
  waves: number;
}

/** 单个节点的未解析变量。 */
export interface GraphUnresolvedVars {
  nodeId: string;
  vars: string[];
}

/** 单个节点的重试留痕。 */
export interface GraphRetryInfo {
  nodeId: string;
  attempt: number;
  maxAttempts: number;
}

/** 图运行概览（由图级事件折叠得出）。 */
export interface GraphRunSummary {
  started: GraphStartedInfo | null;
  completed: GraphCompletedInfo | null;
  /** 变量未解析清单（按事件序；同节点合并）。 */
  unresolved: GraphUnresolvedVars[];
  /** 重试清单（按事件序）。 */
  retried: GraphRetryInfo[];
}

const num = (v: unknown, dflt = 0): number => (typeof v === 'number' && Number.isFinite(v) ? v : dflt);
const str = (v: unknown): string => (typeof v === 'string' ? v : '');

/**
 * 折叠图级事件 → 运行概览。
 *
 * ⭐ 语义约定：
 * - `started`/`completed` 取**最后一条**（同一次运行多次发时以最后为准）；
 * - `unresolved` 按节点**合并**（同一节点多次报未解析 ⇒ 合并成一个清单，变量去重）；
 * - `retried` 逐条保留（每次重试都是一条过程痕迹）。
 */
export function graphRunSummary(events: WireEvent[]): GraphRunSummary {
  const out: GraphRunSummary = { started: null, completed: null, unresolved: [], retried: [] };
  const unresolvedByNode = new Map<string, Set<string>>();
  for (const ev of events) {
    const p = ev.payload ?? {};
    switch (ev.type) {
      case 'chain_graph_started':
        out.started = { nodeCount: num(p.node_count), edgeCount: num(p.edge_count) };
        break;
      case 'chain_graph_completed':
        out.completed = {
          aborted: str(p.aborted),
          executed: num(p.executed),
          skipped: num(p.skipped),
          waves: num(p.waves),
        };
        break;
      case 'chain_node_var_unresolved': {
        const nodeId = str(p.node_id);
        if (!nodeId) break;
        const vars = Array.isArray(p.vars) ? p.vars.filter((v): v is string => typeof v === 'string') : [];
        const set = unresolvedByNode.get(nodeId) ?? new Set<string>();
        vars.forEach((v) => set.add(v));
        unresolvedByNode.set(nodeId, set);
        break;
      }
      case 'chain_node_retried': {
        const nodeId = str(p.node_id);
        if (!nodeId) break;
        out.retried.push({
          nodeId,
          attempt: num(p.attempt),
          maxAttempts: num(p.max_attempts),
        });
        break;
      }
      default:
        break;
    }
  }
  out.unresolved = [...unresolvedByNode.entries()].map(([nodeId, vars]) => ({ nodeId, vars: [...vars] }));
  return out;
}
