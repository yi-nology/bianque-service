// 旧实现转调壳（批次五百五十六 P3-b task-4d2）：实现体已搬入投影层
// （runtime/projections/observationRounds.ts），此处纯 re-export 同名同型导出。
// 消费方（ObservationFeed / SpecialistGroup）已直接读投影层；本壳仅供遗留 import 兜底。
// 等价性判据 = observationTrajectory.golden.json。
// 注意与 utils/timeline/rounds.ts（timeline 路线 buildRounds）同名不同义，勿混。
export { buildRounds, groupByAgent } from '../runtime/projections/observationRounds';
