// v3 图模型结构编辑（ChainDagEditor 拆分件，批611）：增删节点 / 连边 / 断边 / 改 id / 改 case /
// 框选批量删除 + 节点属性改写。全部由 useGraphEditing 收拢，主组件原逻辑逐字搬迁
//（失败即不改数据：半截写入比拒绝更坏——用户看到的是「连上了」但图是坏的）。
import { App as AntApp } from 'antd';

import {
  GRAPH_PORT_OUT,
  GRAPH_VERSION,
  cloneGraph,
  connectGraphEdge,
  disconnectGraphEdge,
  graphNodeType,
  nextGraphNodeId,
  newGraphNode,
  reconnectGraphEdge,
  removeGraphCase,
  removeGraphNode,
  renameGraphCase,
  renameGraphNode,
} from '../../../utils/chainGraph';
import type { ChainSpecVM, GraphEdgeVM, GraphNodeVM, GraphOpResult } from '../../../utils/chainGraph';

// 与主组件 applySpec 同签名（提交进撤销栈；coalesceKey 相同且时间窗内合成一次撤销）。
export type ApplySpec = (next: ChainSpecVM | ((prev: ChainSpecVM) => ChainSpecVM), opts?: { coalesceKey?: string }) => void;

export interface GraphEditing {
  mutateGraph: (fn: (nodes: GraphNodeVM[], edges: GraphEdgeVM[]) => GraphOpResult | void) => GraphOpResult | void;
  addGraphNodeOfType: (type: string) => void;
  removeGraphNodeById: (id: string) => void;
  removeSelectedEdge: () => void;
  // 边重连：改这条边的终点（源与端口不动）。防环判据在算子里（摘边后判）。
  reconnectEdgeTo: (newTo: string) => void;
  // 改节点 id：id 是事件/续跑/变量引用的锚点，边上的 from/to 必须同步改。
  renameGraphNodeById: (oldId: string, newId: string) => void;
  // 改 case id：case id 即**出边端口名** ⇒ 改名必须**同步改边**（批次四百三十六）。
  renameGraphCaseById: (nodeId: string, oldCaseId: string, newCaseId: string) => void;
  // 删 case：连带摘掉指向它的边（留着就是悬空端口 ⇒ 保存被拒）。
  removeGraphCaseById: (nodeId: string, caseId: string) => void;
  // 图模型节点属性改写（v3）：只改选中节点，id 变更走 renameGraphNodeById（要同步边）。
  updateGraphNode: (patch: Partial<GraphNodeVM>) => void;
  // 框选批量删除（v3）：一次编辑 ⇒ 一次撤销（整批一起回来）。
  removeMultiSelected: () => void;
}

export function useGraphEditing(opts: {
  spec: ChainSpecVM;
  applySpec: ApplySpec;
  selected: string | null;
  selectedEdgeIdx: number;
  multiSelected: string[];
  setSelected: (s: string | null) => void;
  setSelectedEdge: (s: string | null) => void;
  setMultiSelected: (ids: string[]) => void;
}): GraphEditing {
  const { spec, applySpec, selected, selectedEdgeIdx, multiSelected, setSelected, setSelectedEdge, setMultiSelected } = opts;
  const { message } = AntApp.useApp();

  const mutateGraph = (fn: (nodes: GraphNodeVM[], edges: GraphEdgeVM[]) => GraphOpResult | void): GraphOpResult | void => {
    const { nodes, edges } = cloneGraph(spec.nodes ?? [], spec.edges ?? []);
    const res = fn(nodes, edges);
    if (res === undefined || res.ok) {
      applySpec({ ...spec, version: spec.version ?? GRAPH_VERSION, nodes, edges });
    }
    return res;
  };

  const addGraphNodeOfType = (type: string): void => {
    const id = nextGraphNodeId(spec.nodes ?? []);
    const node = newGraphNode(type, id);
    const from = selected && selected !== id ? selected : null;
    mutateGraph((nodes, edges) => {
      nodes.push(node);
      // 选中节点时默认接在它下游（与 v2「在此之后添加节点」同款手感）；
      // 源是 condition 节点时端口取它的首个 case（case id 即端口名）。
      if (from && nodes.some((n) => n.id === from)) {
        const src = nodes.find((n) => n.id === from);
        const port =
          src && graphNodeType(src) === 'condition'
            ? (src.cases ?? []).map((c) => c.id).find((c) => !!c) ?? GRAPH_PORT_OUT
            : GRAPH_PORT_OUT;
        connectGraphEdge(nodes, edges, from, id, port);
      }
    });
    setSelected(id);
    setSelectedEdge(null);
  };

  const removeGraphNodeById = (id: string): void => {
    mutateGraph((nodes, edges) => {
      removeGraphNode(nodes, edges, id);
    });
    if (selected === id) setSelected(null);
    setSelectedEdge(null);
  };

  const removeSelectedEdge = (): void => {
    if (selectedEdgeIdx < 0) return;
    mutateGraph((_nodes, edges) => {
      disconnectGraphEdge(edges, selectedEdgeIdx);
    });
    setSelectedEdge(null);
  };

  const reconnectEdgeTo = (newTo: string): void => {
    if (selectedEdgeIdx < 0) return;
    const res = mutateGraph((nodes, edges) => reconnectGraphEdge(nodes, edges, selectedEdgeIdx, newTo));
    if (res && !res.ok) {
      message.warning(res.reason ?? '改终点失败');
      return;
    }
    message.success(`边终点已改为 ${newTo}`);
  };

  const renameGraphNodeById = (oldId: string, newId: string): void => {
    const trimmed = newId.trim();
    if (!trimmed || trimmed === oldId) return;
    const res = mutateGraph((nodes, edges) => renameGraphNode(nodes, edges, oldId, trimmed));
    if (res && !res.ok) {
      message.warning(res.reason ?? '改 id 失败');
      return;
    }
    setSelected(trimmed);
  };

  const renameGraphCaseById = (nodeId: string, oldCaseId: string, newCaseId: string): void => {
    const trimmed = newCaseId.trim();
    if (!trimmed || trimmed === oldCaseId) return;
    const res = mutateGraph((nodes, edges) => renameGraphCase(nodes, edges, nodeId, oldCaseId, trimmed));
    if (res && !res.ok) {
      message.warning(res.reason ?? '改分支 id 失败');
    }
  };

  const removeGraphCaseById = (nodeId: string, caseId: string): void => {
    const res = mutateGraph((nodes, edges) => removeGraphCase(nodes, edges, nodeId, caseId));
    if (res && !res.ok) {
      message.warning(res.reason ?? '删除分支失败');
    }
  };

  const updateGraphNode = (patch: Partial<GraphNodeVM>): void => {
    if (!selected) return;
    const nodes = cloneGraph(spec.nodes ?? [], spec.edges ?? []).nodes;
    const node = nodes.find((n) => n.id === selected);
    if (!node) return;
    Object.assign(node, patch);
    applySpec({ ...spec, nodes }, { coalesceKey: `node:${selected}:${Object.keys(patch).join(',')}` });
  };

  const removeMultiSelected = (): void => {
    if (multiSelected.length === 0) return;
    const { nodes, edges } = cloneGraph(spec.nodes ?? [], spec.edges ?? []);
    let removed = 0;
    for (const id of multiSelected) {
      if (removeGraphNode(nodes, edges, id).ok) removed++;
    }
    if (removed === 0) {
      setMultiSelected([]);
      return;
    }
    applySpec({ ...spec, version: spec.version ?? GRAPH_VERSION, nodes, edges });
    setMultiSelected([]);
    setSelected(null);
    setSelectedEdge(null);
    message.success(`已删除 ${removed} 个节点（可撤销）`);
  };

  return {
    mutateGraph,
    addGraphNodeOfType,
    removeGraphNodeById,
    removeSelectedEdge,
    reconnectEdgeTo,
    renameGraphNodeById,
    renameGraphCaseById,
    removeGraphCaseById,
    updateGraphNode,
    removeMultiSelected,
  };
}
