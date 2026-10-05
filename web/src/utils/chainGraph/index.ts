// 诊断链 spec 的图模型层（spec 2026-09-18-chain-v2-workflow）：YAML ↔ 步骤树 ↔ DAG
// 拓扑三向转换 + 校验清单 + 树结构编辑。与后端 internal/agents/chain_v2.go 同语义——
// 服务端是唯一法律，这里只是保存前的即时预检（问题文案逐条对齐 Go 版）。
// 节点路径（path）寻址约定："2"=主链第 3 步；"2/then/0"=condition 命中分支第 1 步；
// "3/branch/0/1"=parallel 第 1 分支第 2 步。画布节点 id 与之同源，编辑直达。
//
// 分片：types=VM 类型+元表；spec=YAML 序列化+校验；treeOps=路径寻址与树编辑；
// layout=DAG 几何布局引擎。此处逐名全量 re-export，消费方一律从 './chainGraph' 导入。

export type {
  ChainWhenVM,
  ChainBranchVM,
  ChainStepVM,
  ChainSpecVM,
  ChainNodeType,
  ChainTypeMeta,
} from './types';
export {
  CHAIN_TYPE_META,
  chainTypeMeta,
  stepType,
  flattenCount,
  CHAIN_NODE_MAX,
} from './types';

export { parseChainSpec, dumpChainSpec, templateChainSpec, newStep, validateChainSteps, issuePathOf } from './spec';

export {
  getStep,
  insertAfter,
  appendIntoBranch,
  appendBranch,
  removeBranch,
  removeStep,
  replaceStep,
  moveStep,
  cloneSteps,
} from './treeOps';

export type { DagNodeVM, DagEdgeVM, DagGraphVM } from './layout';
export { DAG_NODE_W, DAG_NODE_H, stepBadgeText, problemNodePaths, buildChainGraph } from './layout';
