// 连线/重连的端口与目标算子（ChainDagEditor 拆分件，批611）：
// 纯计算部分抽为纯函数；连线三态（connectMode/connectFrom/connectPort）收进
// useGraphConnect hook（主组件原 handler 逐字搬迁，成环拒绝/成功提示行为不变）。
import { useState } from 'react';
import { App as AntApp } from 'antd';

import { GRAPH_PORT_OUT, connectGraphEdge, graphNodePorts, reconnectCandidates } from '../../../utils/chainGraph';
import type { GraphEdgeVM, GraphNodeVM, GraphOpResult } from '../../../utils/chainGraph';

// 图编辑提交接口（与主组件 mutateGraph 同签名；由 useGraphEditing 提供）。
export type MutateGraph = (fn: (nodes: GraphNodeVM[], edges: GraphEdgeVM[]) => GraphOpResult | void) => GraphOpResult | void;

// 连线端口候选（纯）：源节点可用的出边端口（condition=case id，其它=out/fail）。
export function connectPortOptionsOf(nodes: GraphNodeVM[], from: string | null): string[] {
  const src = nodes.find((n) => n.id === from);
  return src ? graphNodePorts(src) : [GRAPH_PORT_OUT];
}

// 边重连的候选终点（纯，排除源节点自身的判据在 reconnectCandidates 算子内）。
// edgeIdx < 0（未选中边）返回空列表。
export function reconnectTargetOptionsOf(nodes: GraphNodeVM[], edges: GraphEdgeVM[], edgeIdx: number): string[] {
  if (edgeIdx < 0) return [];
  return reconnectCandidates(nodes, edges, edgeIdx);
}

export interface GraphConnect {
  connectMode: boolean;
  connectFrom: string | null;
  connectPort: string;
  setConnectPort: (port: string) => void;
  // 画布点节点=发起连线（取源节点的首个可用端口）。
  beginConnect: (from: string) => void;
  // 画布再点目标节点=完成连线（成环即拒并提示原因——与连边同款纪律）。
  completeConnect: (to: string) => void;
  // 「结束连线」/切换连线模式关闭。
  endConnect: () => void;
  toggleConnectMode: () => void;
}

export function useGraphConnect(opts: { nodes: GraphNodeVM[]; mutateGraph: MutateGraph }): GraphConnect {
  const { nodes, mutateGraph } = opts;
  const { message } = AntApp.useApp();
  const [connectMode, setConnectMode] = useState(false);
  const [connectFrom, setConnectFrom] = useState<string | null>(null);
  const [connectPort, setConnectPort] = useState(GRAPH_PORT_OUT);

  const beginConnect = (from: string): void => {
    const ports = connectPortOptionsOf(nodes, from);
    setConnectMode(true);
    setConnectFrom(from);
    setConnectPort(ports[0]);
  };

  const completeConnect = (to: string): void => {
    const from = connectFrom;
    if (!from || from === to) return;
    const res = mutateGraph((ns, es) => connectGraphEdge(ns, es, from, to, connectPort));
    if (res && !res.ok) {
      message.warning(res.reason ?? '连线被拒');
      return;
    }
    message.success(`已连接 ${from} → ${to}${connectPort && connectPort !== GRAPH_PORT_OUT ? `（端口 ${connectPort}）` : ''}`);
  };

  const endConnect = (): void => {
    setConnectFrom(null);
    setConnectMode(false);
  };

  const toggleConnectMode = (): void => {
    if (connectMode) {
      setConnectMode(false);
      setConnectFrom(null);
    } else {
      setConnectMode(true);
    }
  };

  return { connectMode, connectFrom, connectPort, setConnectPort, beginConnect, completeConnect, endConnect, toggleConnectMode };
}
