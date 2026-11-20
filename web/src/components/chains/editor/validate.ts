// 链画布编辑器的校验派生（ChainDagEditor 拆分件，批611；批621 v3 单模型化）：
// problems/nodeCount/nodeBudget 的纯计算 + 校验清单点击定位的纯计算 + 选中态自愈 hook。
// v2 树模型已退役：校验/定位/自愈只走图模型法治面。
import { useEffect } from 'react';
import type { Dispatch, SetStateAction } from 'react';

import {
  GRAPH_NODE_MAX,
  graphIssueEdgeIndex,
  graphIssueNodeId,
  validateGraphSpec,
} from '../../../utils/chainGraph';
import type { ChainSpecVM } from '../../../utils/chainGraph';

// 保存前预检派生：问题清单 + 节点计数 + 节点预算（v3 图模型）。
export interface SpecValidation {
  problems: string[];
  nodeCount: number;
  nodeBudget: number;
}

export function deriveSpecValidation(spec: ChainSpecVM): SpecValidation {
  return {
    problems: validateGraphSpec(spec),
    nodeCount: (spec.nodes ?? []).length,
    nodeBudget: GRAPH_NODE_MAX,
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

export function issueLocate(issue: string): IssueLocate {
  const path = graphIssueNodeId(issue);
  const edgeIdx = graphIssueEdgeIndex(issue);
  return { path, edgeIdx, target: path ?? (edgeIdx !== null ? `e${edgeIdx}` : null) };
}

type SetState<T> = Dispatch<SetStateAction<T>>;

// 选中态自愈：撤销/删节点后，选中的节点/边可能已不存在 ⇒ 清除悬空选中。
export function useSelectionHeal(opts: {
  spec: ChainSpecVM;
  selected: string | null;
  selectedEdge: string | null;
  multiSelected: string[];
  setSelected: SetState<string | null>;
  setSelectedEdge: SetState<string | null>;
  setMultiSelected: SetState<string[]>;
}): void {
  const { spec, selected, selectedEdge, multiSelected, setSelected, setSelectedEdge, setMultiSelected } = opts;
  useEffect(() => {
    if (selected && !(spec.nodes ?? []).some((n) => n.id === selected)) setSelected(null);
    if (selectedEdge) {
      const m = /^e(\d+)$/.exec(selectedEdge);
      if (!m || !(spec.edges ?? [])[Number(m[1])]) setSelectedEdge(null);
    }
    if (multiSelected.length > 0) {
      const alive = multiSelected.filter((id) => (spec.nodes ?? []).some((n) => n.id === id));
      if (alive.length !== multiSelected.length) setMultiSelected(alive);
    }
  }, [spec, selected, selectedEdge, multiSelected, setSelected, setSelectedEdge, setMultiSelected]);
}
