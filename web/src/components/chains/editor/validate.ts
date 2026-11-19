// 链画布编辑器的校验派生（ChainDagEditor 拆分件，批611）：
// problems/nodeCount/nodeBudget 的纯计算 + 校验清单点击定位的纯计算 + 选中态自愈 hook。
// 全部无副作用（除 useSelectionHeal 的状态自愈，系主组件 effect 逐字搬迁）。
import { useEffect } from 'react';
import type { Dispatch, SetStateAction } from 'react';

import {
  CHAIN_NODE_MAX,
  GRAPH_NODE_MAX,
  flattenCount,
  getStep,
  graphIssueEdgeIndex,
  graphIssueNodeId,
  isGraphSpec,
  issuePathOf,
  validateChainSteps,
  validateGraphSpec,
} from '../../../utils/chainGraph';
import type { ChainSpecVM } from '../../../utils/chainGraph';

// 保存前预检派生：问题清单 + 节点计数 + 节点预算（v2 树/v3 图双模型分派）。
export interface SpecValidation {
  problems: string[];
  nodeCount: number;
  nodeBudget: number;
}

export function deriveSpecValidation(spec: ChainSpecVM): SpecValidation {
  const graphMode = isGraphSpec(spec);
  return {
    problems: graphMode ? validateGraphSpec(spec) : validateChainSteps(spec.steps),
    nodeCount: graphMode ? (spec.nodes ?? []).length : flattenCount(spec.steps),
    nodeBudget: graphMode ? GRAPH_NODE_MAX : CHAIN_NODE_MAX,
  };
}

// 边选中态 "e12" → 边下标（非法形态返回 -1）。
export function parseEdgeSelection(selectedEdge: string | null): number {
  return selectedEdge && /^e\d+$/.test(selectedEdge) ? Number(selectedEdge.slice(1)) : -1;
}

// 校验问题行 → 画布定位目标：节点路径优先，其次边下标（"e<idx>"）；无定位信息全 null。
export interface IssueLocate {
  path: string | null;
  edgeIdx: number | null;
  target: string | null;
}

export function issueLocate(issue: string, graphMode: boolean): IssueLocate {
  const path = graphMode ? graphIssueNodeId(issue) : issuePathOf(issue);
  const edgeIdx = graphMode ? graphIssueEdgeIndex(issue) : null;
  return { path, edgeIdx, target: path ?? (edgeIdx !== null ? `e${edgeIdx}` : null) };
}

type SetState<T> = Dispatch<SetStateAction<T>>;

// 选中态自愈：撤销/删节点后，选中的节点/边可能已不存在 ⇒ 清除悬空选中。
// （主组件原 useEffect 逐字搬迁；依赖面与触发时机不变。）
export function useSelectionHeal(opts: {
  graphMode: boolean;
  spec: ChainSpecVM;
  selected: string | null;
  selectedEdge: string | null;
  multiSelected: string[];
  setSelected: SetState<string | null>;
  setSelectedEdge: SetState<string | null>;
  setMultiSelected: SetState<string[]>;
}): void {
  const { graphMode, spec, selected, selectedEdge, multiSelected, setSelected, setSelectedEdge, setMultiSelected } = opts;
  useEffect(() => {
    if (graphMode) {
      if (selected && !(spec.nodes ?? []).some((n) => n.id === selected)) setSelected(null);
      if (selectedEdge) {
        const m = /^e(\d+)$/.exec(selectedEdge);
        if (!m || !(spec.edges ?? [])[Number(m[1])]) setSelectedEdge(null);
      }
      if (multiSelected.length > 0) {
        const alive = multiSelected.filter((id) => (spec.nodes ?? []).some((n) => n.id === id));
        if (alive.length !== multiSelected.length) setMultiSelected(alive);
      }
    } else if (selected && !getStep(spec.steps, selected)) {
      setSelected(null);
    }
  }, [graphMode, spec, selected, selectedEdge, multiSelected, setSelected, setSelectedEdge, setMultiSelected]);
}
