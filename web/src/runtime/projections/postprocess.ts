// 时间线后处理投影（批次五百五十六 P3-b）。
// 承 `utils/timeline/postprocess.ts`：审计通知聚合 / 重试步骤折叠 / 通用外壳合并（防刷屏形态变换）。
// 当前为转调版：实现体仍在旧模块，本文件只转发同名导出；
// 等价性测试钉住「转调不漂移」，搬实现体时由它兜底。
import type { TimelineItem } from '../../types/domain';
import {
  aggregateAuditNotices as oldAggregate,
  collapseRetriedSteps as oldCollapse,
  mergeGeneralistShells as oldMerge,
} from '../../utils/timeline/postprocess';

export function aggregateAuditNotices(items: TimelineItem[]): TimelineItem[] {
  return oldAggregate(items);
}

export function collapseRetriedSteps(items: TimelineItem[]): TimelineItem[] {
  return oldCollapse(items);
}

export function mergeGeneralistShells(items: TimelineItem[]): TimelineItem[] {
  return oldMerge(items);
}
