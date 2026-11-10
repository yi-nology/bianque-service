// 用户输入排队态派生投影（批次五百五十六 P3-b）。
// 承 `utils/timeline/queueState.ts`：排队/接管/已续跑/已移除/已作废判定 + 排队徽标真值。
// 当前为转调版：实现体仍在旧模块，本文件只转发同名导出；
// 等价性测试钉住「转调不漂移」，搬实现体时由它兜底。
import type { WireEvent } from '../../types/domain';
import {
  pendingQueueCount as oldPendingQueueCount,
  queueStateOf as oldQueueStateOf,
} from '../../utils/timeline/queueState';

export type { UserMsgQueueState } from '../../utils/timeline/queueState';

export function queueStateOf(ev: WireEvent, sorted: WireEvent[]) {
  return oldQueueStateOf(ev, sorted);
}

export function pendingQueueCount(events: WireEvent[]): number {
  return oldPendingQueueCount(events);
}
