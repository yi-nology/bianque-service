// timeline barrel：原 utils/timeline.ts 的全部公开导出逐字全量 re-export——
// 对外 `from './timeline'`（含测试/stepTree 的静态与动态 import）路径与名字均不变。
//
// 批次五百五十六 P3-b：`buildTimeline` 的**实现体**已搬入投影层
// （runtime/projections/conversation.ts）。此处保留同名同参的转调壳 ⇒ 调用点零改动
// （既有测试与调用点一行不改），回归面收窄到新投影内部。
// task-4d1：mappers/rounds/findText/queueState/postprocess 实现体亦已搬入投影层
// （runtime/projections/*.ts），本目录各子模块同为纯 re-export 转调壳；
// 等价性判据 = runtime/projections/timelineDerived.golden.json。
import { conversationItems } from '../../runtime/projections/conversation';
import type { ApprovalView, SessionView, StepView } from '../../types/api';
import type { TimelineItem, WireEvent } from '../../types/domain';

/** 旧名转调壳：实现见 runtime/projections/conversation.ts（conversationItems）。 */
export function buildTimeline(
  session: SessionView,
  steps: StepView[],
  events: WireEvent[],
  approvals: Record<string, ApprovalView>,
  report: string | null,
): TimelineItem[] {
  return conversationItems({ session, steps, events, approvals, report });
}
export {
  isReportShaped,
  obsFromEvent,
  unwrapToolResult,
  usageDigestFromEvent,
} from './mappers';
export { buildRounds } from './rounds';
export type { RoundSegment, RoundStatus } from './rounds';
export { findTextOf, obsFindText } from './findText';
export { pendingQueueCount, queueStateOf } from './queueState';
export type { UserMsgQueueState } from './queueState';
