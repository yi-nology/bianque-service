// buildThoughtStream：跨步骤的思考流视图模型（全局"思维流"数据源）。
// 观测/用量/思考窗归附语义见 runtime/projections/thought.ts。
//
// 批次五百五十六 P3-b task-4b：**实现体已搬入投影层**（runtime/projections/thought.ts，
// deltaKey/DeltaBucket/ThinkSpan 一并迁入，store 改为从投影 re-export ⇒ store⇄投影
// 环解除）。此处保留同名同参的转调壳 ⇒ 调用点零改动；等价性判据 =
// runtime/projections/thought.golden.json（搬迁前旧实现 + 冻结时钟固化的输出快照）。
export { buildThoughtStream, streamAgents } from '../runtime/projections/thought';
export type { ThoughtStreamItem } from '../runtime/projections/thought';
