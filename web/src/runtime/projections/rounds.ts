// 轮级折叠分段（timeline 路线）投影（批次五百五十六 P3-b）。
// 承 `utils/timeline/rounds.ts`：TimelineItem[] → RoundSegment[]（轮组折叠/收尾/汇总计数）。
// 当前为转调版：实现体仍在旧模块，本文件只转发同名导出；
// 等价性测试钉住「转调不漂移」，搬实现体时由它兜底。
import type { TimelineItem, WireEvent } from '../../types/domain';
import type { RoundSegment } from '../../utils/timeline/rounds';
import { buildRounds as oldBuildRounds } from '../../utils/timeline/rounds';

export type { RoundSegment, RoundStats, RoundStatus } from '../../utils/timeline/rounds';

export function buildRounds(items: TimelineItem[], finished: WireEvent[]): RoundSegment[] {
  return oldBuildRounds(items, finished);
}
