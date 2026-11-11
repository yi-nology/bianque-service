// 旧实现转调壳（批次五百五十六 P3-b task-4d1）：实现体已搬入投影层
// （runtime/projections/rounds.ts），此处纯 re-export 同名同型导出 ⇒
// barrel 与既有调用点零改动。等价性判据 = timelineDerived.golden.json。
// 注意与 utils/rounds.ts（ObservationVM 路线 buildRounds）同名不同义，勿混。
export { buildRounds } from '../../runtime/projections/rounds';
export type { RoundSegment, RoundStats, RoundStatus } from '../../runtime/projections/rounds';
