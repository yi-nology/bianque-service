// buildExecTimeline：步骤簿记 → timeline 图表 spec（执行时间线确定性派生，批次二百六十）。
//
// 批次五百五十六 P3-b task-4c1：**实现体已搬入投影层**（runtime/projections/trajectory.ts，
// 投影名 execTimeline）。此处保留同名同参的转调壳 ⇒ 调用点零改动，回归面收窄到新投影
// 内部；等价性判据 = runtime/projections/trajectory.golden.json（搬迁前旧实现固化的
// 输出快照）。
export { execTimeline as buildExecTimeline, fmtDur } from '../runtime/projections/trajectory';
export type { ExecStepLike } from '../runtime/projections/trajectory';
