// 运行轨迹投影模型投影（批次五百五十六 P3-b）。
// 承 `components/workbench/trajectory/trajectoryModel.ts`：事件 → 轨迹行/泳道/指标（判定面单源，组件只渲染）。
// 当前为转调版：实现体仍在旧模块，本文件只转发同名导出；
// 等价性测试钉住「转调不漂移」，搬实现体时由它兜底。
import type {
  TrajectoryKind,
  TrajectoryLane,
  TrajectoryMetrics,
  TrajectoryRow,
} from '../../components/workbench/trajectory/trajectoryModel';
import {
  aggregateMetrics as oldAggregateMetrics,
  buildTrajectoryRows as oldBuildTrajectoryRows,
  classifyEvent as oldClassifyEvent,
  eventTime as oldEventTime,
  formatSpan as oldFormatSpan,
  laneForKind as oldLaneForKind,
  titleOf as oldTitleOf,
} from '../../components/workbench/trajectory/trajectoryModel';

export type {
  TrajectoryKind,
  TrajectoryLane,
  TrajectoryMetrics,
  TrajectoryRow,
} from '../../components/workbench/trajectory/trajectoryModel';

export function laneForKind(kind: TrajectoryKind): TrajectoryLane {
  return oldLaneForKind(kind);
}

export function classifyEvent(ev: Parameters<typeof oldClassifyEvent>[0]): TrajectoryKind {
  return oldClassifyEvent(ev);
}

export function eventTime(ev: Parameters<typeof oldEventTime>[0]): number {
  return oldEventTime(ev);
}

export function titleOf(ev: Parameters<typeof oldTitleOf>[0]): string {
  return oldTitleOf(ev);
}

export function buildTrajectoryRows(events: Parameters<typeof oldBuildTrajectoryRows>[0]): TrajectoryRow[] {
  return oldBuildTrajectoryRows(events);
}

export function aggregateMetrics(rows: TrajectoryRow[]): TrajectoryMetrics {
  return oldAggregateMetrics(rows);
}

export function formatSpan(ms: number): string {
  return oldFormatSpan(ms);
}
