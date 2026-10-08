// 用量账本纯函数单测：llm_usage 增量累计（成本/缓存/按模型维度）/ 非 llm_usage 事件透传 /
// 异常 payload 防御 / 服务端汇总与事件账本分离展示（max 不相加）/ token 紧凑格式化。
import { describe, expect, it } from 'vitest';
import { accumulateUsage, displayUsage, emptyUsage, formatTokens, sessionUsageTally } from './usage';
import type { SessionView } from '../types/api';
import type { UsageTally, WireEvent } from '../types/domain';

function usageEv(id: number, payload: Record<string, unknown>): WireEvent {
  return { id, type: 'llm_usage', level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z', payload };
}

describe('accumulateUsage', () => {
  it('llm_usage 按 agent 与 model 双维度增量累计，cost/cache 一并累加', () => {
    let t = emptyUsage();
    t = accumulateUsage(t, usageEv(1, { agent: 'platform/ask-ops', model: 'm1', prompt_tokens: 1000, completion_tokens: 100, cached_tokens: 300 }));
    t = accumulateUsage(t, usageEv(2, { agent: 'platform/ask-ops', model: 'm1', prompt_tokens: 500, completion_tokens: 50, cost_usd: 0.0021 }));
    t = accumulateUsage(t, usageEv(3, { agent: 'specialists/io-analysis', model: 'm2', prompt_tokens: 2000, completion_tokens: 800, cost_usd: 0.005 }));
    expect(t.promptTokens).toBe(3500);
    expect(t.completionTokens).toBe(950);
    expect(t.llmCalls).toBe(3);
    expect(t.cachedTokens).toBe(300);
    expect(t.costUsd).toBeCloseTo(0.0071, 10);
    expect(t.byAgent['platform/ask-ops']).toEqual({ prompt: 1500, completion: 150, calls: 2, cached: 300, reasoning: 0, costUsd: 0.0021 });
    expect(t.byAgent['specialists/io-analysis']).toEqual({ prompt: 2000, completion: 800, calls: 1, cached: 0, reasoning: 0, costUsd: 0.005 });
    expect(t.byModel['m1']).toEqual({ prompt: 1500, completion: 150, calls: 2, cached: 300, reasoning: 0, costUsd: 0.0021 });
    expect(t.byModel['m2']).toEqual({ prompt: 2000, completion: 800, calls: 1, cached: 0, reasoning: 0, costUsd: 0.005 });
  });

  it('非 llm_usage 事件原样返回同一引用（不触发渲染）', () => {
    const t = emptyUsage();
    const out = accumulateUsage(t, { id: 1, type: 'reasoning', level: 'info', session_id: 's1', occurred_at: '' });
    expect(out).toBe(t);
  });

  it('异常 payload 不炸不产生负数：缺字段/负值/非数字均按 0 处理，缺 agent 落 unknown', () => {
    let t = emptyUsage();
    t = accumulateUsage(t, usageEv(1, {}));
    t = accumulateUsage(t, usageEv(2, { prompt_tokens: 'abc', completion_tokens: -5 }));
    t = accumulateUsage(t, usageEv(3, {} as Record<string, unknown>));
    expect(t.promptTokens).toBe(0);
    expect(t.completionTokens).toBe(0);
    expect(t.llmCalls).toBe(3);
    expect(t.costUsd).toBe(0);
    expect(t.cachedTokens).toBe(0);
    expect(t.byAgent.unknown).toEqual({ prompt: 0, completion: 0, calls: 3, cached: 0, reasoning: 0, costUsd: 0 });
    expect(t.byModel.unknown.calls).toBe(3);
  });
});

describe('sessionUsageTally / displayUsage', () => {
  const session = (over: Partial<SessionView>): SessionView => ({
    session_id: 's1', case_id: 'c1', owner: '', entry: '', host: '', status: 'running',
    current_step: '', title: '', final_report: '', trace_id: '',
    prompt_tokens: 0, completion_tokens: 0, llm_calls: 0, cost_usd: 0,
    pinned_expert: '', policy_mode: '', thinking: '', auto_continues: 0,
    goal_status: '', goal_iteration: 0, cluster: '', goal_next_action: '',
    memory_summary: '', memory_pendings: 0, conv_mode: '', custom_instruction: '',
    target_pending: false, pending_question: '', pending_options: '',
    ...over,
  });
  const serverOf = (prompt: number, completion: number, calls: number): UsageTally =>
    sessionUsageTally(session({ prompt_tokens: prompt, completion_tokens: completion, llm_calls: calls }));

  it('服务端汇总列 → 独立账本：只含四个标量，明细维度为空（不与事件账本混算）', () => {
    const t = sessionUsageTally(session({ prompt_tokens: 20000, completion_tokens: 9600, llm_calls: 16, cost_usd: 0.05 }));
    expect(t.promptTokens).toBe(20000);
    expect(t.completionTokens).toBe(9600);
    expect(t.llmCalls).toBe(16);
    expect(t.costUsd).toBeCloseTo(0.05, 10);
    expect(t.cachedTokens).toBe(0);
    expect(t.byAgent).toEqual({});
    expect(t.byModel).toEqual({});
  });

  it('两账本重合（SSE 全量回放 = 服务端汇总）取 max 不相加——修复 REST 先到 + 回放 2× 翻倍', () => {
    const events = emptyUsage();
    for (let i = 0; i < 16; i++) {
      events.promptTokens += 1600;
      events.completionTokens += 25;
      events.llmCalls += 1;
    }
    const d = displayUsage(events, serverOf(25600, 400, 16));
    expect(d.llmCalls).toBe(16); // 修复前：32（服务端汇总先并入，回放再全量累加）
    expect(d.promptTokens).toBe(25600);
    expect(d.completionTokens).toBe(400);
  });

  it('断线丢事件：服务端汇总更全 → 取服务端', () => {
    const events = emptyUsage();
    events.promptTokens = 1000;
    events.completionTokens = 100;
    events.llmCalls = 1;
    const d = displayUsage(events, serverOf(9000, 900, 9));
    expect(d.llmCalls).toBe(9);
    expect(d.promptTokens).toBe(9000);
  });

  it('服务端滞后：取事件账本；cached/明细维度只有事件账本有', () => {
    const events = emptyUsage();
    events.promptTokens = 25600;
    events.completionTokens = 400;
    events.llmCalls = 16;
    events.cachedTokens = 400;
    events.byAgent['a'] = { prompt: 25600, completion: 400, calls: 16, cached: 400, costUsd: 0.03 };
    const d = displayUsage(events, serverOf(9000, 900, 9));
    expect(d.llmCalls).toBe(16);
    expect(d.promptTokens).toBe(25600);
    expect(d.cachedTokens).toBe(400);
    expect(d.byAgent['a']?.calls).toBe(16);
  });

  it('服务端账本缺失（详情未回）时原样返回事件账本（同一引用）', () => {
    const events = emptyUsage();
    expect(displayUsage(events, null)).toBe(events);
  });
});

describe('formatTokens', () => {
  it('紧凑格式化', () => {
    expect(formatTokens(0)).toBe('0');
    expect(formatTokens(999)).toBe('999');
    expect(formatTokens(12345)).toBe('12.3k');
    expect(formatTokens(2_500_000)).toBe('2.50M');
  });
});
