// metrics 投影（P2）：事件 → 首屏/头部的纯量指标。纯函数，保留结构共享。
//
// 为什么单成一层：P3 要把 conversation/steps 也迁到 projections/，视图只读投影。
// P2 先迁 metrics——它**纯累加、无渲染耦合**，迁错了最多是数字错，不会连渲染树一起崩。
//
// 为什么累加**委托** utils/usage.accumulateUsage 而不是自己写一遍：用量账本已有
// cached/reasoning/unpriced/byAgent/byModel 六维口径（含「免费 vs 未配价」这个必须
// 区分的事实），再写一份累加器就是第二个真相源，两份必然漂移——本仓实弹教训是
// 「两处装配点不一致＝至少一处少字段」。本层只补它**没有**的那一维：延迟。
import { accumulateUsage, emptyUsage } from '../../utils/usage';
import type { UsageTally, WireEvent } from '../../types/domain';

export interface MetricsState {
  /** 事件账本（与事件窗口解耦的增量累计；口径单源在 utils/usage）。 */
  usage: UsageTally;
  /** 最近一次 LLM 调用耗时（ms）；0 = 尚无数据。**取 last 不累加**：它是「当前速度」不是总量。 */
  latencyMs: number;
}

export function emptyMetrics(): MetricsState {
  return { usage: emptyUsage(), latencyMs: 0 };
}

/** 取非负有限数；非法/负值返回 null（负值不钳零而保留上一次：延迟是观测量，负数是坏数据）。 */
function nonNeg(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : null;
}

/**
 * 应用一条事件。非 llm_usage 事件**返回同一引用**（结构共享；视图可据此跳过重渲染）。
 * 负/非数值延迟不改写上一值——把坏数据当 0 会让「变快了」这个信号造假。
 */
export function applyMetrics(prev: MetricsState, ev: WireEvent): MetricsState {
  if (ev.type !== 'llm_usage') return prev;
  const usage = accumulateUsage(prev.usage, ev);
  const lat = nonNeg(ev.payload?.latency_ms);
  if (lat === null) {
    return usage === prev.usage ? prev : { ...prev, usage };
  }
  return { usage, latencyMs: lat };
}
