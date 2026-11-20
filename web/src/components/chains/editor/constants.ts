// 链画布编辑器常量：自定义链 slug 校验 + 图模型节点类型下拉（ChainDagEditor 拆分件）。
// v2 树模型已退役（批621）：TYPE_OPTIONS（七类含 parallel）随之删除。
import { CHAIN_TYPE_META, GRAPH_NODE_TYPES } from '../../../utils/chainGraph';

// 图模型（v3）节点类型下拉：六类（parallel 在图模型退役——并发靠多条出边表达）。
export const GRAPH_TYPE_OPTIONS = GRAPH_NODE_TYPES.map((value) => ({
  value,
  label: `${CHAIN_TYPE_META[value].label}·${CHAIN_TYPE_META[value].desc}`,
}));

export const CUSTOM_SLUG_RE = /^workflow\/custom\/[a-z0-9-]+$/;
