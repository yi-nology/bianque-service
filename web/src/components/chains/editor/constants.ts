// 链画布编辑器常量：节点类型下拉选项与自定义链 slug 校验（ChainDagEditor 拆分件）。
import { CHAIN_TYPE_META } from '../../../utils/chainGraph';

export const TYPE_OPTIONS = Object.entries(CHAIN_TYPE_META).map(([value, m]) => ({ value, label: `${m.label}·${m.desc}` }));

export const CUSTOM_SLUG_RE = /^workflow\/custom\/[a-z0-9-]+$/;
