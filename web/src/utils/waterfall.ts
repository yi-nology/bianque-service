// 「诊断大脑」故障时间线纯逻辑面（批次二百三十一）：事件窗 → 墙钟时间轴瀑布模型。
// 排障的两个问题「什么时候开始坏的」「时间花在哪了」，此前大脑里只有数字（审批等待
// 文本行/工具时延列表/环节章回 chips）；这里把窗内事实投影到一根真实时间轴上。
//
// 批次五百五十六 P3-b task-4c1：**派生函数实现体已搬入投影层**
//（runtime/projections/waterfall.ts）。此处保留数据常量与同名转调壳 ⇒ 调用点零改动；
// 等价性判据 = runtime/projections/waterfall.golden.json（搬迁前旧实现固化的输出快照）。
// 数据常量 WF_DENSITY_BUCKETS/WF_LANES_MAX 定义已随派生函数迁入投影层；此处 re-export 保持对外路径不变。
export { WF_DENSITY_BUCKETS, WF_LANES_MAX } from '../runtime/projections/waterfall';

export {
  buildWaterfall,
  cutoffForTimeMs,
  fmtDur,
  utcHMS,
  timeTicks,
} from '../runtime/projections/waterfall';

export type {
  WaterfallLane,
  WaterfallMark,
  WaterfallApproval,
  WaterfallModel,
} from '../runtime/projections/waterfall';
