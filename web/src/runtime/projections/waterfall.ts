// 瀑布时序投影（批次五百五十六 P3-b）。
// 承 `utils/waterfall.ts`：事件窗 → 墙钟时间轴瀑布模型（环节章回/审批 span/链节旗标/
// 密度带）。确定性派生、零后端、零 LLM。
//
// 当前为转调版：实现体仍在 utils/waterfall.ts，本文件只转发**派生函数与类型**；
// 常量（WF_DENSITY_BUCKETS/WF_LANES_MAX）不转发，搬迁归属由 Task 4c 定。
// 等价性测试（brain.test.ts）钉住「转调不漂移」。
export {
  buildWaterfall,
  cutoffForTimeMs,
  fmtDur,
  utcHMS,
  timeTicks,
} from '../../utils/waterfall';

export type {
  WaterfallLane,
  WaterfallMark,
  WaterfallApproval,
  WaterfallModel,
} from '../../utils/waterfall';
