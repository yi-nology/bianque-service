// 旧实现转调壳（批次五百五十六 P3-b task-4d2）：实现体已搬入投影层
// （runtime/projections/trajectoryModel.ts），此处纯 re-export 同名同型导出。
// 消费组件已直接读投影层；本壳仅供遗留 import 兜底。
// 等价性判据 = observationTrajectory.golden.json。
export {
  aggregateMetrics,
  buildTrajectoryRows,
  classifyEvent,
  eventTime,
  formatSpan,
  laneForKind,
  titleOf,
} from '../../../runtime/projections/trajectoryModel';
export type {
  TrajectoryKind,
  TrajectoryLane,
  TrajectoryMetrics,
  TrajectoryRow,
} from '../../../runtime/projections/trajectoryModel';
