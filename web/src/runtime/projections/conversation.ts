// 对话流投影（批次五百五十六 P3-b）。
//
// 本文件是「对话流条目」的唯一派生点。此前 `utils/timeline/assemble.ts` 的
// `buildTimeline` 是唯一实现，但**调用面在视图里**（EventTimeline 直接 import 派生
// 工具）⇒ 视图层与派生层耦合，投影单层无从谈起。
//
// 迁移期策略：**先转调、后搬实现**。转调版保证任何时刻只有一份真实现；
// 等价性测试钉住行为不变后，才把实现体搬进来并删旧文件。
import type { ApprovalView, SessionView, StepView } from '../../types/api';
import type { TimelineItem, WireEvent } from '../../types/domain';
import { buildTimeline } from '../../utils/timeline/assemble';

export interface ConversationInput {
  session: SessionView | null;
  steps: StepView[];
  events: WireEvent[];
  approvals: Record<string, ApprovalView>;
  report: string | null;
}

export function conversationItems(input: ConversationInput): TimelineItem[] {
  const { session, steps, events, approvals, report } = input;
  if (!session) return [];
  return buildTimeline(session, steps, events, approvals, report);
}
