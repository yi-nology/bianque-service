// 大脑观测台派生投影（批次五百五十六 P3-b）。
// 承 `utils/brain.ts`：事件窗 → 脑区活跃度/状态环/病灶链/代谢/审批等待/环节段等
// 确定性派生。零 LLM、零编造。
//
// 当前为转调版：实现体仍在 utils/brain.ts，本文件只转发**派生函数与类型**；
// 常量（REGION_DEFS/GROUP_COLORS/TYPE_NOUN/PATHWAYS/CHAIN_LABELS 等数据面）不转发，
// 搬迁归属由 Task 4c 定。等价性测试（brain.test.ts）钉住「转调不漂移」。
export {
  regionOf,
  pathwayStates,
  projectionActive,
  regionActivities,
  regionStates,
  unmappedEvents,
  eventIsAnomaly,
  regionEvents,
  regionStats,
  regionDistribution,
  loadBaselines,
  recordSample,
  baselineMeanFor,
  baselineDelta,
  eventCardText,
  playbackNarration,
  expandableText,
  chainHit,
  chainWindowStart,
  regionShortLabel,
  failureChain,
  firstAnomalyIndex,
  metabolismByAgent,
  approvalWaits,
  toolLatencyTop,
  stepSegments,
  distributionFromHistogram,
  mergeBaselineSamples,
  topRegionShare,
  meanOfSamples,
  regionTokenBurn,
} from '../../utils/brain';

export type {
  BrainRegion,
  BrainPathway,
  PathwayState,
  RegionActivity,
  RegionStatus,
  RegionState,
  RegionStats,
  BaselineSample,
  PlaybackReadout,
  ChainHop,
  ChainGroup,
  FailureChain,
  MetabolismRow,
  ApprovalWait,
  ApprovalWaitSummary,
  ToolLatency,
  StepMeta,
  StepSegment,
} from '../../utils/brain';
