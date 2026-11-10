// 投影层门面（P2 起）：视图只读投影结果，事件 → 状态的翻译集中在此目录。
// P2 只有 metrics；P3-b 起 conversation（对话流条目）也落此层，steps 留待后续批次
// （与组件拆分同批，避免同时改数据形状与渲染树、出问题分不清是哪边的锅）。
export type { MetricsState } from './metrics';
export { applyMetrics, emptyMetrics } from './metrics';
export type { ConversationInput } from './conversation';
export { conversationItems } from './conversation';
