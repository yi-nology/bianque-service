// wire→VM 事件映射投影（批次五百五十六 P3-b）。
// 承 `utils/timeline/mappers.ts`：SSE 事件 → 观测/用量/路由树/槽位/澄清选项/占位骨架视图模型碎片。
// 当前为转调版：实现体仍在旧模块，本文件只转发同名导出；
// 等价性测试钉住「转调不漂移」，搬实现体时由它兜底。
import type { ApprovalView, SessionView, StepView } from '../../types/api';
import type {
  ClarifyOption,
  CredentialGuideCard,
  IntentSlotView,
  ObservationVM,
  RouteTraceNode,
  UsageDigest,
  WireEvent,
} from '../../types/domain';
import {
  clarifyOptionsFrom as oldClarifyOptionsFrom,
  guideFrom as oldGuideFrom,
  isReportShaped as oldIsReportShaped,
  levelOf as oldLevelOf,
  obsFromEvent as oldObsFromEvent,
  placeholderApproval as oldPlaceholderApproval,
  programOf as oldProgramOf,
  routeTraceFrom as oldRouteTraceFrom,
  slotsFrom as oldSlotsFrom,
  spillHintOf as oldSpillHintOf,
  stubStep as oldStubStep,
  unwrapToolResult as oldUnwrapToolResult,
  usageDigestFromEvent as oldUsageDigestFromEvent,
} from '../../utils/timeline/mappers';

export function levelOf(ev: WireEvent): 'info' | 'warn' | 'error' {
  return oldLevelOf(ev);
}

export function unwrapToolResult(raw: string): string {
  return oldUnwrapToolResult(raw);
}

export function spillHintOf(output: string): { locator?: string; truncated: boolean } {
  return oldSpillHintOf(output);
}

export function programOf(tool: string, args: string): string | undefined {
  return oldProgramOf(tool, args);
}

export function isReportShaped(text: string): boolean {
  return oldIsReportShaped(text);
}

export function obsFromEvent(ev: WireEvent): ObservationVM | null {
  return oldObsFromEvent(ev);
}

export function usageDigestFromEvent(prev: UsageDigest | undefined, ev: WireEvent): UsageDigest {
  return oldUsageDigestFromEvent(prev, ev);
}

export function stubStep(ev: WireEvent): StepView {
  return oldStubStep(ev);
}

export function placeholderApproval(ev: WireEvent, session: SessionView): ApprovalView {
  return oldPlaceholderApproval(ev, session);
}

export function routeTraceFrom(raw: unknown): RouteTraceNode[] | undefined {
  return oldRouteTraceFrom(raw);
}

export function slotsFrom(raw: unknown): Record<string, IntentSlotView> | undefined {
  return oldSlotsFrom(raw);
}

export function clarifyOptionsFrom(raw: unknown): ClarifyOption[] | undefined {
  return oldClarifyOptionsFrom(raw);
}

export function guideFrom(raw: unknown): CredentialGuideCard | undefined {
  return oldGuideFrom(raw);
}
