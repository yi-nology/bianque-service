// 工作流 spec 的图模型层：两套模型并存——
//   - v2 树模型（顶层无 version）：YAML ↔ 步骤树 ↔ DAG 拓扑 + 树结构编辑；
//   - v3 图模型（顶层 version ≥ 3）：YAML ↔ 节点/边图 + 图校验 + 图编辑。
// 与后端 internal/agents/chain_v2.go + graph_v3.go 同语义——服务端是唯一法律，
// 这里只是保存前的即时预检（问题文案逐条对齐 Go 版）。
//
// 分片：types=VM 类型+元表；spec=YAML 序列化+校验清单；graphOps=图/树编辑算子；
// layout=DAG 几何布局引擎。此处逐名全量 re-export，消费方一律从 './chainGraph' 导入。

export type {
  ChainWhenVM,
  ChainBranchVM,
  ChainStepVM,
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
  stepType,
  flattenCount,
  CHAIN_NODE_MAX,
  GRAPH_VERSION,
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

export {
  parseChainSpec,
  dumpChainSpec,
  templateChainSpec,
  templateGraphSpec,
  newStep,
  newGraphNode,
  validateChainSteps,
  validateGraph,
  validateGraphNode,
  validateGraphSpec,
  validateGraphWhen,
  parseVarRefs,
  issuePathOf,
  graphIssueNodeId,
  graphIssueEdgeIndex,
} from './spec';
export type { VarRefVM } from './spec';

export {
  // 图模型算子（v3）
  cloneGraph,
  nextGraphNodeId,
  renameGraphNode,
  removeGraphNode,
  connectGraphEdge,
  disconnectGraphEdge,
  wouldCreateCycle,
  upstreamNodeIds,
  graphNodePorts,
  migrateTreeToGraph,
  // 树模型遗留算子（v2）
  getStep,
  insertAfter,
  appendIntoBranch,
  appendBranch,
  removeBranch,
  removeStep,
  replaceStep,
  moveStep,
  cloneSteps,
} from './graphOps';
export type { GraphOpResult } from './graphOps';

export type { DagNodeVM, DagEdgeVM, DagGraphVM } from './layout';
export { DAG_NODE_W, DAG_NODE_H, stepBadgeText, problemNodePaths, buildChainGraph, buildGraphDag } from './layout';
