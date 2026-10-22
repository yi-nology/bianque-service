// 链画布编辑器常量：节点类型下拉选项与自定义链 slug 校验（ChainDagEditor 拆分件）。
import { CHAIN_TYPE_META, GRAPH_NODE_TYPES } from '../../../utils/chainGraph';

export const TYPE_OPTIONS = Object.entries(CHAIN_TYPE_META).map(([value, m]) => ({ value, label: `${m.label}·${m.desc}` }));

// 图模型（v3）节点类型下拉：六类（parallel 在图模型退役——并发靠多条出边表达）。
export const GRAPH_TYPE_OPTIONS = GRAPH_NODE_TYPES.map((value) => ({
  value,
  label: `${CHAIN_TYPE_META[value].label}·${CHAIN_TYPE_META[value].desc}`,
}));

export const CUSTOM_SLUG_RE = /^workflow\/custom\/[a-z0-9-]+$/;
