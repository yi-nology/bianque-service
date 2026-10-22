// 会话用量账本（纯函数）：llm_usage 事件增量累计 + 服务端汇总独立记账。
// 为什么增量累计而不是从 events 事后聚合：store 的事件窗口有上限（MAX_EVENTS），
// 长会话会丢最老的事件——账本从第一个事件就开始攒，与事件窗口解耦。
// 为什么服务端汇总是独立账本而非并入事件账本：两源覆盖同一批事件，相加必然重复计费
// （实弹 2026-09-09：打开已结束会话，REST 详情先并入 16 次调用，SSE 全量回放再 +16 → 2×）。
// 展示层用 displayUsage 取 max——两个账本各自精确，max 永不翻倍，任一源缺/滞后时取更全者。
import type { SessionView } from '../types/api';
import type { UsageDigest, UsageTally, WireEvent } from '../types/domain';

export function emptyUsage(): UsageTally {
  return {
    promptTokens: 0,
    completionTokens: 0,
    cachedTokens: 0,
    reasoningTokens: 0,
    llmCalls: 0,
    costUsd: 0,
    unpricedCalls: 0,
    byAgent: {},
    byModel: {},
  };
}

function uint(v: unknown): number {
  return typeof v === 'number' && Number.isFinite(v) && v > 0 ? Math.floor(v) : 0;
}

function fnum(v: unknown): number {
  return typeof v === 'number' && Number.isFinite(v) && v > 0 ? v : 0;
}

function bumpDigest(map: Record<string, UsageDigestLike>, key: string, d: UsageDigestLike): void {
  const cur = map[key] ?? { prompt: 0, completion: 0, calls: 0 };
  map[key] = {
    prompt: cur.prompt + d.prompt,
    completion: cur.completion + d.completion,
    calls: cur.calls + d.calls,
    cached: (cur.cached ?? 0) + (d.cached ?? 0),
    reasoning: (cur.reasoning ?? 0) + (d.reasoning ?? 0),
    costUsd: (cur.costUsd ?? 0) + (d.costUsd ?? 0),
    unpricedCalls: (cur.unpricedCalls ?? 0) + (d.unpricedCalls ?? 0),
  };
}

interface UsageDigestLike {
  prompt: number;
  completion: number;
  calls: number;
  cached?: number;
  reasoning?: number;
  costUsd?: number;
  unpricedCalls?: number;
}

// 累计一条 llm_usage 事件；非该类型事件原样返回（引用相等，方便上层跳过渲染）。
// byAgent/byModel/cachedTokens 是本地明细维度（服务端汇总列没有，max 合并不覆盖）。
export function accumulateUsage(prev: UsageTally, ev: WireEvent): UsageTally {
  if (ev.type !== 'llm_usage') return prev;
  const prompt = uint(ev.payload?.prompt_tokens);
  const completion = uint(ev.payload?.completion_tokens);
  const cached = uint(ev.payload?.cached_tokens);
  const reasoning = uint(ev.payload?.reasoning_tokens);
  const costUsd = fnum(ev.payload?.cost_usd);
  // 「价格未知」信号（后端 internal/engine/scheduler/usage.go：计价状态为 PriceUnpriced 时
  // 打 cost_unpriced=true；已计价但金额为 0 的免费模型**不带**这个键）。
  // 为什么必须读这个键：没有它，前端只能拿「cost_usd 缺省」反推「没配价」——而那恰恰把
  // 「运维显式配 0 单价的免费模型」误报成「未配置定价」（台账 §8.17.6 #3 的前端半边）。
  const unpriced = ev.payload?.cost_unpriced === true ? 1 : 0;
  const next: UsageTally = {
    promptTokens: prev.promptTokens,
    completionTokens: prev.completionTokens,
    cachedTokens: prev.cachedTokens,
    reasoningTokens: prev.reasoningTokens,
    llmCalls: prev.llmCalls,
    costUsd: prev.costUsd,
    unpricedCalls: prev.unpricedCalls,
    byAgent: { ...prev.byAgent },
    byModel: { ...prev.byModel },
  };
  const agent = typeof ev.payload?.agent === 'string' ? ev.payload.agent : '';
  const model = typeof ev.payload?.model === 'string' ? ev.payload.model : '';
  const d: UsageDigestLike = { prompt, completion, calls: 1, cached, reasoning, costUsd, unpricedCalls: unpriced };
  next.promptTokens += prompt;
  next.completionTokens += completion;
  next.cachedTokens += cached;
  next.reasoningTokens += reasoning;
  next.llmCalls += 1;
  next.costUsd += costUsd;
  next.unpricedCalls += unpriced;
  if (agent) bumpDigest(next.byAgent, agent, d);
  else bumpDigest(next.byAgent, 'unknown', d);
  bumpDigest(next.byModel, model || 'unknown', d);
  return next;
}

// 服务端权威汇总列（详情/列表回包）→ 独立账本：与事件账本分开记，明细维度（byAgent/
// byModel/cached）服务端没有，留空——展示层与事件账本 max 合并时自然回退到事件侧。
// unpricedCalls 服务端**没有**对应列（bq_session 只存 cost_usd 总数），故恒 0：
// 「没配价」这个判据只存在于逐次事件上，服务端汇总列带不出来。
export function sessionUsageTally(s: SessionView | null | undefined): UsageTally {
  return {
    promptTokens: uint(s?.prompt_tokens),
    completionTokens: uint(s?.completion_tokens),
    cachedTokens: 0,
    reasoningTokens: 0,
    llmCalls: uint(s?.llm_calls),
    costUsd: fnum(s?.cost_usd),
    unpricedCalls: 0,
    byAgent: {},
    byModel: {},
  };
}

// 展示口径：标量字段取两账本 max（各自精确、覆盖同一批事件，max 即更全者，绝不相加）；
// cached/byAgent/byModel 只有事件账本有，原样透出。server 为 null（详情未回）时原样透传。
export function displayUsage(events: UsageTally, server: UsageTally | null): UsageTally {
  if (!server) return events;
  return {
    promptTokens: Math.max(events.promptTokens, server.promptTokens),
    completionTokens: Math.max(events.completionTokens, server.completionTokens),
    cachedTokens: events.cachedTokens,
    reasoningTokens: events.reasoningTokens,
    llmCalls: Math.max(events.llmCalls, server.llmCalls),
    costUsd: Math.max(events.costUsd, server.costUsd),
    unpricedCalls: events.unpricedCalls,
    byAgent: events.byAgent,
    byModel: events.byModel,
  };
}

// 成本口径四态——「没配价」与「免费」是两件事，混起来就是把账目缺口说成「没花钱」。
//
// priced   = 事件面带 cost_usd（已计价；金额可能为 0，那是运维显式配的 0 单价）
// unpriced = 事件面带 cost_unpriced（该模型没配单价 → 账目缺口，指标面可告警）
// free     = 逐次事件到齐且都「已计价但金额为 0」→ 免费模型，是明确意图不是缺口
// unknown  = 判据不完备（没看到逐次事件 / 事件窗口丢了老事件）→ 别猜，明确说不知道
export type CostVerdict = 'priced' | 'unpriced' | 'free' | 'unknown';

export function costVerdict(events: UsageTally, server: UsageTally | null): CostVerdict {
  const merged = displayUsage(events, server);
  if (merged.costUsd > 0) return 'priced';
  if (events.unpricedCalls > 0) return 'unpriced';
  // 「已计价但金额为 0」这个判据**只存在于逐次事件**上：服务端汇总列只有一个 cost_usd
  // 总数，带不出「是免费模型还是没配价」。所以「没看到 cost_unpriced」只有在逐次事件
  // 到齐时才等于「已计价」——否则（长会话事件窗口 MAX_EVENTS 丢了老事件）只能判 unknown。
  if (events.llmCalls === 0) return 'unknown';
  if (server && server.llmCalls > events.llmCalls) return 'unknown';
  return 'free';
}

// 12345 → "12.3k"（token 面板紧凑显示；<1000 原值）。
export function formatTokens(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0';
  if (n < 1000) return String(Math.floor(n));
  if (n < 1000_000) return `${(n / 1000).toFixed(1)}k`;
  return `${(n / 1000_000).toFixed(2)}M`;
}

// UsageDigest 值相等（VM 每次重建引用全变，memo comparator 用；undefined 与 undefined 相等）。
// unpricedCalls 也要比：漏比会让「该模型没配价」这个判据在 memo 后面静默不更新——
// 表现是运维看到的成本口径与实际记账不一致，且没有任何报错。
export function usageEqual(a?: UsageDigest, b?: UsageDigest): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.prompt === b.prompt && a.completion === b.completion && a.calls === b.calls &&
    a.cached === b.cached && a.reasoning === b.reasoning && a.costUsd === b.costUsd &&
    (a.unpricedCalls ?? 0) === (b.unpricedCalls ?? 0)
  );
}
