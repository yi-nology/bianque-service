// 历史分页预取判据（批次六百四十一，ZCode historyPrefetchTriggerPx 对标）：「加载更早」
// 从手动按钮升级为滚动即得——接近顶部前 2 个视口高度即自动补页，用户不用先把按钮
// 瞄准再点。手动钮保留为首帧兜底与加载态指示。
//
// # 判据面
//
// - 阈值：scrollTop < clientHeight × 2（ZCode historyPrefetchTriggerPx 同量级——
//   两个视口高度，滚动节奏里足够提前装填，又不会还没往上翻就抢跑）；
// - 前提：还有缺段（eventsDropped>0 且未补到会话起点）、未在加载中、容器可量
//   （clientHeight>0——jsdom/隐藏容器不触发，防未挂载即抢跑）。
// 纯函数便于钉判据；接线在 EventTimeline 的 scroll 监听（passive）。
export const PREFETCH_VIEWPORTS = 2;

export function shouldPrefetchEarlier(
  scrollTop: number,
  clientHeight: number,
  opts: { hasMore: boolean; loading: boolean; exhausted: boolean },
): boolean {
  if (!opts.hasMore || opts.loading || opts.exhausted) return false;
  if (clientHeight <= 0) return false;
  return scrollTop < clientHeight * PREFETCH_VIEWPORTS;
}
