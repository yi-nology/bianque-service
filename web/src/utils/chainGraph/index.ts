// 工作流 spec 的图模型层（v3 单模型，批621 起 v2 树模型退役）：
// YAML ↔ 节点/边图 + 图校验 + 图编辑 + DAG 几何布局。
// 与后端 internal/agents/graph_v3.go 同语义——服务端是唯一法律，这里只是保存前的
// 即时预检（问题文案逐条对齐 Go 版）。v2 旧链由 parseChainSpec 显式拒绝（数据作废）。
//
// 分片：types=VM 类型+元表；parse/dump/template/validate=YAML 序列化+校验清单；
// graphOps=图编辑算子；layout=DAG 几何布局引擎。消费方一律从 './chainGraph' 导入。

export type {
  ChainSpecVM,
  ChainNodeType,
  ChainTypeMeta,
  GraphWhenVM,
  GraphCaseVM,
  GraphRetryVM,
  GraphNodeVM,
  GraphEdgeVM,
} from './types';
export {
  CHAIN_TYPE_META,
  chainTypeMeta,
  GRAPH_VERSION,
  GRAPH_DEPTH_MAX,
  GRAPH_NODE_MAX,
  GRAPH_NODE_ID_RE,
  GRAPH_NODE_TYPES,
  GRAPH_ON_ERRORS,
  GRAPH_PORT_OUT,
  GRAPH_PORT_FAIL,
  GRAPH_CASE_DEFAULT,
  graphNodeType,
  graphEffectiveOnError,
  isGraphSpec,
} from './types';

// spec.ts 已按批611 拆为 parse/dump/template/validate 四文件（本桶逐名重接，消费方零改动）。
export { isLegacyChainYaml, parseChainSpec } from './parse';
export { dumpChainSpec } from './dump';
export { templateGraphSpec, newGraphNode } from './template';
export {
  validateGraph,
  validateGraphNode,
  validateGraphSpec,
  validateGraphWhen,
  parseVarRefs,
  graphIssueNodeId,
  graphIssueEdgeIndex,
} from './validate';
export type { VarRefVM } from './validate';

export {
  // 图模型算子（v3）
  cloneGraph,
  nextGraphNodeId,
  removeGraphCase,
  renameGraphCase,
  renameGraphNode,
  removeGraphNode,
  connectGraphEdge,
  disconnectGraphEdge,
  reconnectGraphEdge,
  reconnectCandidates,
  wouldCreateCycle,
  upstreamNodeIds,
  graphNodePorts,
} from './graphOps';
export type { GraphOpResult } from './graphOps';

// 撤销/重做历史栈（快照式；编辑器用）
export {
  HISTORY_LIMIT,
  HISTORY_COALESCE_MS,
  createHistory,
  historyCanUndo,
  historyCanRedo,
  pushHistory,
  undoHistory,
  redoHistory,
} from './history';
export type { HistoryEntry, HistoryState, HistoryPushOptions } from './history';

// 编辑辅助纯函数（变量插入 / when.value 文本↔值 / default_value 类型化）
export {
  DEFAULT_VALUE_KINDS,
  DEFAULT_VALUE_KIND_LABELS,
  insertVarToken,
  whenValueToText,
  whenValueFromText,
  whenFromText,
  defaultValueKind,
  defaultValueToText,
  defaultValueFromText,
  convertDefaultValue,
} from './edit';
export type { CaretRange, DefaultValueKind } from './edit';

export type { DagNodeVM, DagEdgeVM, DagGraphVM, EdgeCurveVM } from './layout';
export {
  DAG_NODE_W,
  DAG_NODE_H,
  EDGE_BOW_MAX,
  EDGE_LONG_DX,
  stepBadgeText,
  buildGraphDag,
  edgeCurve,
} from './layout';
