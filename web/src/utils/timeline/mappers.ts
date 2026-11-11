// 旧实现转调壳（批次五百五十六 P3-b task-4d1）：实现体已搬入投影层
// （runtime/projections/mappers.ts），此处纯 re-export 同名同型导出 ⇒
// barrel 与既有调用点零改动。等价性判据 = timelineDerived.golden.json。
export {
  clarifyOptionsFrom,
  guideFrom,
  isReportShaped,
  levelOf,
  obsFromEvent,
  placeholderApproval,
  programOf,
  routeTraceFrom,
  slotsFrom,
  spillHintOf,
  stubStep,
  unwrapToolResult,
  usageDigestFromEvent,
} from '../../runtime/projections/mappers';
