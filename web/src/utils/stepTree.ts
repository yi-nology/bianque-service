// buildStepTree：steps[] 按 parent_step_id 建树（控制台"树形"视图数据源）。
// 观测/用量按 step_id 归附到节点；父环节缺失的孤儿提升为根（详情与事件不一致时不丢数据）。
// 纯函数：与 buildTimeline 共用 obsFromEvent/用量解析，两视图语义一致。
//
// 批次五百五十六 P3-b：**实现体已搬入投影层**（runtime/projections/steps.ts，
// 投影名 stepTree/treeFindIndex）。此处保留同名同参的转调壳 ⇒ 调用点零改动，
// 回归面收窄到新投影内部；等价性判据 = runtime/projections/steps.golden.json
//（搬迁前旧实现固化的输出快照）。
export {
  stepTree as buildStepTree,
  treeFindIndex as buildTreeFind,
  treeContextOf,
} from '../runtime/projections/steps';
export type { TreeFindIndex } from '../runtime/projections/steps';
