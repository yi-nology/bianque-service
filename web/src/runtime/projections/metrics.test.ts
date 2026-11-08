// metrics 投影（P2）：纯函数、结构共享、坏数据不改写。
//
// 判据都打在**决定点**上：① 累加 vs 赋值（改成赋值 ⇒ 累加用例红）；② 非用量事件
// 返回同一引用（结构共享是「视图可跳过重渲染」的前提，改成新建对象就白丢了）；
// ③ 延迟取 last（累加会随事件数线性膨胀）；④ 坏延迟（负/NaN/缺失）不改写上一值
// ——把坏数据写成 0 会让「变快了」这个信号造假。
import { describe, expect, it } from 'vitest';
import { applyMetrics, emptyMetrics } from './metrics';
import type { WireEvent } from '../../types/domain';

function usage(over: Record<string, unknown> = {}, id = 1): WireEvent {
  return { id, type: 'llm_usage', level: 'info', session_id: 's1', payload: over } as WireEvent;
}

describe('applyMetrics', () => {
  it('llm_usage 累加（不是赋值）：两次调用求和', () => {
    let m = emptyMetrics();
    m = applyMetrics(m, usage({ prompt_tokens: 100, completion_tokens: 10, cost_usd: 0.001 }, 1));
    m = applyMetrics(m, usage({ prompt_tokens: 50, completion_tokens: 5, cost_usd: 0.002 }, 2));
    expect(m.usage.promptTokens).toBe(150);
    expect(m.usage.completionTokens).toBe(15);
    expect(m.usage.llmCalls).toBe(2);
    expect(m.usage.costUsd).toBeCloseTo(0.003, 10);
  });

  it('非用量事件：返回同一引用（结构共享，视图可跳过重渲染）', () => {
    const m = emptyMetrics();
    expect(applyMetrics(m, { id: 2, type: 'step_started', level: 'info', session_id: 's1' } as WireEvent)).toBe(m);
  });

  it('延迟取 last 而不是累加', () => {
    let m = emptyMetrics();
    m = applyMetrics(m, usage({ latency_ms: 800 }, 1));
    m = applyMetrics(m, usage({ latency_ms: 1200 }, 2));
    expect(m.latencyMs).toBe(1200);
  });

  it('坏延迟（负数/NaN/缺失）不改写上一值——钳零会把坏数据说成 0ms', () => {
    let m = applyMetrics(emptyMetrics(), usage({ latency_ms: 900 }, 1));
    m = applyMetrics(m, usage({ latency_ms: -5 }, 2));
    expect(m.latencyMs).toBe(900);
    m = applyMetrics(m, usage({ latency_ms: Number.NaN }, 3));
    expect(m.latencyMs).toBe(900);
    m = applyMetrics(m, usage({}, 4));
    expect(m.latencyMs).toBe(900);
  });

  it('词表外类型不动指标（metrics 只认 llm_usage）', () => {
    const m = emptyMetrics();
    expect(applyMetrics(m, { id: 3, type: 'brand_new_thing', level: 'info', session_id: 's1' } as WireEvent)).toBe(m);
  });

  it('0 延迟是有效观测（不是「没有数据」）', () => {
    const m = applyMetrics(applyMetrics(emptyMetrics(), usage({ latency_ms: 700 }, 1)), usage({ latency_ms: 0 }, 2));
    expect(m.latencyMs).toBe(0);
  });
});
