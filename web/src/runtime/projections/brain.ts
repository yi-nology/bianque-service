// 大脑观测台派生投影（批次五百五十六 P3-b task-4c2a）。
//
// 本文件承 utils/brain.ts 第一批派生函数（region 活动/状态面 + 工具/事件卡面，
// 共 15 个）的实现体（**搬移，非重写**——下方函数体逐字来自旧文件，只有 import 路径
// 变化；旧模块 utils/brain.ts 保留全部数据常量 REGION_DEFS/GROUP_COLORS/TYPE_NOUN/
// PATHWAYS/EVENT_VERB/CHAIN_LABELS/CHAIN_WARN_TYPES/BASELINE_* 与未搬迁函数的
// 实现，被搬走的一批改同名 re-export，调用点零改动）。
// 事件窗 → 脑区活跃度/状态环/通路流量/盲区/异常判定/聚合统计/事件卡文本/代谢/
// 工具时延等确定性派生。零 LLM、零编造。
// 数据常量驻 utils/brain.ts，本层 import 消费（projections → utils/brain 单向）；
// utils/brain.ts 对本层被搬函数的 re-export 是 ESM 循环引用——常量只在函数体内
// 被消费（调用期绑定，非模块顶层），提升语义下安全；全量搬迁完成后由后续批次
// 按 4c1 先例（c4dcef38）统一收口。
// 等价性判据 = 本目录 brain.golden.json（搬迁前旧实现固化的输出快照）。
import type { WireEvent } from '../../types/domain';
import { PATHWAYS, REGION_DEFS } from '../../utils/brain';
import type {
  BrainRegion,
  MetabolismRow,
  PathwayState,
  RegionActivity,
  RegionState,
  RegionStats,
  ToolLatency,
} from '../../utils/brain';

export function regionOf(type: string): BrainRegion | null {
  for (const r of REGION_DEFS) {
    if (r.types.includes(type)) return r;
    if (r.prefixes?.some((p) => type.startsWith(p))) return r;
  }
  return null;
}

function eventMatches(ev: WireEvent, types: string[], prefixes?: string[]): boolean {
  if (types.includes(ev.type)) return true;
  return prefixes?.some((p) => ev.type.startsWith(p)) ?? false;
}

export function pathwayStates(events: WireEvent[], cutoff: number): PathwayState[] {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const counts = PATHWAYS.map((pw) =>
    window.reduce((n, ev) => n + (eventMatches(ev, pw.types, pw.prefixes) ? 1 : 0), 0),
  );
  const max = Math.max(1, ...counts);
  return PATHWAYS.map((pathway, i) => ({
    pathway,
    count: counts[i],
    intensity: Math.sqrt(counts[i] / max),
  }));
}

// projectionActive 一期丘脑投射线判据（向后兼容保留；渲染走 pathwayStates）。
export function projectionActive(events: WireEvent[], cutoff: number): boolean {
  return events
    .slice(0, Math.max(0, Math.min(cutoff, events.length)))
    .some((e) => e.type === 'intent_routed');
}

const RECENT_CAP = 5;

// regionActivities 事件窗（cutoff 前的切片）→ 各脑区活跃度。无事件的脑区 magnitude=0
//（仍渲染解剖位，灰环——脑图是解剖结构不是热力图，区域恒在）。
export function regionActivities(events: WireEvent[], cutoff: number): RegionActivity[] {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const byRegion = new Map<string, { arr: WireEvent[]; last: number }>();
  window.forEach((ev, i) => {
    const r = regionOf(ev.type);
    if (!r) return;
    const slot = byRegion.get(r.key) ?? { arr: [], last: -1 };
    slot.arr.push(ev);
    slot.last = i;
    byRegion.set(r.key, slot);
  });
  const max = Math.max(1, ...[...byRegion.values()].map((s) => s.arr.length));
  return REGION_DEFS.map((region) => {
    const slot = byRegion.get(region.key);
    const arr = slot?.arr ?? [];
    return {
      region,
      count: arr.length,
      magnitude: Math.sqrt(arr.length / max),
      recent: arr.slice(-RECENT_CAP).reverse(),
      lastIndex: slot?.last ?? -1,
    };
  });
}

const BREATH_TAIL = 3; // 窗内最后 3 条内有过活动 → 呼吸

// 判据：
// - error：本区窗内出现 level==='error' 事件（后端错误级发布点：session_finished 失败
//   收尾/report_violation/dispatch_denied/tool_identity_violation），或环节收口
//   step_finished 带 status==='failed'（调度失败落在前额叶）。
// - waiting：审批门（基底节）提请计数 > 裁决/过期计数（approval_id 配对在 DB 侧，
//   前端窗内计数差即「尚有未决」的充分近似）。
export function regionStates(events: WireEvent[], cutoff: number): Record<string, RegionState> {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const states: Record<string, RegionState> = {};
  for (const r of REGION_DEFS) states[r.key] = { status: 'normal', breathing: false };
  let requested = 0;
  let settled = 0;
  window.forEach((ev, i) => {
    const r = regionOf(ev.type);
    if (!r) return;
    if (ev.level === 'error') states[r.key].status = 'error';
    if (ev.type === 'step_finished' && ev.payload?.status === 'failed') {
      // step_finished 映射在语言区（产出收口），但环节失败是调度责任——前额叶亮红
      states.prefrontal.status = 'error';
    }
    if (r.key === 'basal') {
      if (ev.type === 'approval_requested' || ev.type === 'chain_gate_requested') requested += 1;
      if (ev.type === 'approval_decided' || ev.type === 'approval_expired') settled += 1;
    }
    if (i >= window.length - BREATH_TAIL) states[r.key].breathing = true;
  });
  if (requested > settled) states.basal.status = states.basal.status === 'error' ? 'error' : 'waiting';
  return states;
}

// ── 盲区显形（批次二百二十）：regionOf 不认识的窗内事件不再静默消失——
// 后端事件词表由并行批次持续扩张（二百二十自身就补了 execution_*/chain_parallel
// 三个漏网），未分区计数是映射完备性的在窗自检，点开逐条可跳时间线。
export function unmappedEvents(events: WireEvent[], cutoff: number): WireEvent[] {
  return events
    .slice(0, Math.max(0, Math.min(cutoff, events.length)))
    .filter((ev) => regionOf(ev.type) === null);
}

// ── 异常事件判定（批次二百二十，详情卡「只看异常」与异常行标红共用）：
// error 级事件，或环节收口 step_finished 带 status==='failed'（与 regionStates 的
// error 环判据同源——环亮在脑区，这里落到条目）。
export function eventIsAnomaly(ev: WireEvent): boolean {
  if (ev.level === 'error') return true;
  return ev.type === 'step_finished' && ev.payload?.status === 'failed';
}

export function regionEvents(events: WireEvent[], cutoff: number, regionKey: string): WireEvent[] {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  return window.filter((ev) => regionOf(ev.type)?.key === regionKey);
}

export function regionStats(list: WireEvent[]): RegionStats {
  const byType = new Map<string, number>();
  let errors = 0;
  let latencySum = 0;
  let latencyCount = 0;
  for (const ev of list) {
    byType.set(ev.type, (byType.get(ev.type) ?? 0) + 1);
    if (ev.level === 'error') errors += 1;
    const lat = ev.payload?.latency_ms;
    if (typeof lat === 'number' && lat >= 0) {
      latencySum += lat;
      latencyCount += 1;
    }
  }
  return {
    count: list.length,
    errors,
    byType: [...byType.entries()]
      .map(([type, count]) => ({ type, count }))
      .sort((a, b) => b.count - a.count),
    firstAt: list[0]?.occurred_at,
    lastAt: list[list.length - 1]?.occurred_at,
    latencySum: latencyCount > 0 ? latencySum : undefined,
    latencyCount: latencyCount > 0 ? latencyCount : undefined,
  };
}

export function regionDistribution(events: WireEvent[]): number[] {
  const dist = REGION_DEFS.map(() => 0);
  for (const ev of events) {
    const r = regionOf(ev.type);
    if (r) dist[REGION_DEFS.indexOf(r)] += 1;
  }
  return dist;
}

// ── 事件卡文本 ────────────────────────────────────────────────────────────────
// 悬停/详情卡的行文本：时间 + 类型 + 关键载荷摘要。
export function eventCardText(ev: WireEvent): string {
  const p = ev.payload ?? {};
  const agent = typeof p.agent === 'string' ? p.agent : '';
  let detail = '';
  if (typeof p.preview === 'string') detail = p.preview;
  else if (typeof p.text === 'string') detail = p.text;
  else if (typeof p.conclusion === 'string') detail = p.conclusion;
  else if (ev.type === 'tool_call' && typeof p.tool === 'string') detail = p.tool;
  else if (ev.type === 'tool_result' && typeof p.tool === 'string') detail = p.tool;
  else if (ev.type === 'intent_routed' && typeof p.target === 'string') detail = p.target;
  else if (ev.type === 'intent_routed' && typeof p.expert === 'string') detail = p.expert;
  else if (ev.type === 'session_finished') {
    // 真实载荷两态（生产实弹对拍核实）：正常收尾 {status} / 失败收尾 {error}；reason=旧字段兜底
    if (typeof p.status === 'string') detail = p.status;
    else if (typeof p.error === 'string') detail = p.error;
    else if (typeof p.reason === 'string') detail = p.reason;
  } else if (ev.type === 'llm_usage' && typeof p.model === 'string') detail = p.model;
  else if ((ev.type === 'execution_error' || ev.type === 'execution_result') && typeof p.cmd === 'string') {
    // 受审执行两态（realrun.go）：error 带 error 键，result 带 output 键——cmd 是共同主语
    const tail = typeof p.error === 'string' ? p.error : typeof p.output === 'string' ? p.output : '';
    detail = [p.cmd, tail].filter(Boolean).join(' — ');
  }
  const time = ev.occurred_at?.slice(11, 19) ?? '';
  const body = [agent, detail].filter(Boolean).join(' · ');
  return `${time} ${ev.type}${body ? ' — ' + body.slice(0, 80) : ''}`;
}

// expandableText 详情卡可展开正文：reasoning/text 快照的 payload.text（服务端
// CapReasoning=16000 字符内完整可得）——eventCardText 只给 80 字摘要，展开才读得到
// 「它刚才在想什么」。其余类型 null（不渲染展开钮）。
export function expandableText(ev: WireEvent): string | null {
  if (ev.type !== 'reasoning' && ev.type !== 'text') return null;
  const t = ev.payload?.text;
  return typeof t === 'string' && t.length > 0 ? t : null;
}

// regionShortLabel 「小脑·工具 MCP」→「小脑」（话术/环节章用短名）。
export function regionShortLabel(key: string): string {
  const r = REGION_DEFS.find((x) => x.key === key);
  return r ? r.label.split('·')[0] : key;
}

// ── 代谢面板（批次二百二十二 P1）：llm_usage 按 agent 聚合 token/时长——「谁在烧
// token」。真实载荷键（usage.go 实证）：agent/model/prompt_tokens/completion_tokens/
// cached_tokens/reasoning_tokens/duration_ms/[cost_usd]。不塞解剖位（llm_usage 全落
// 语言区，按脑区归因会失真），独立面板呈现。
export function metabolismByAgent(events: WireEvent[], cutoff: number): MetabolismRow[] {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const byAgent = new Map<string, MetabolismRow>();
  for (const ev of window) {
    if (ev.type !== 'llm_usage') continue;
    const p = ev.payload ?? {};
    const name = typeof p.agent === 'string' && p.agent ? p.agent : '未知';
    const num = (k: string): number => (typeof p[k] === 'number' && p[k] >= 0 ? p[k] : 0);
    const row =
      byAgent.get(name) ??
      ({ agent: name, model: '', calls: 0, prompt: 0, completion: 0, cached: 0, reasoning: 0, durationMs: 0, costUsd: 0 } as MetabolismRow);
    row.calls += 1;
    row.prompt += num('prompt_tokens');
    row.completion += num('completion_tokens');
    row.cached += num('cached_tokens');
    row.reasoning += num('reasoning_tokens');
    row.durationMs += num('duration_ms');
    row.costUsd += num('cost_usd');
    if (typeof p.model === 'string' && p.model) row.model = p.model;
    byAgent.set(name, row);
  }
  return [...byAgent.values()].sort((a, b) => b.prompt + b.completion - (a.prompt + a.completion));
}

// ── 工具时延 top-N（批次二百二十二 P1）：小脑详情卡从「合计」升级「按工具」——
// tool_result 载荷 tool+latency_ms（生产实弹全量在），按合计时延降序。
export function toolLatencyTop(events: WireEvent[], cutoff: number, n = 5): ToolLatency[] {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const byTool = new Map<string, ToolLatency>();
  for (const ev of window) {
    if (ev.type !== 'tool_result') continue;
    const tool = ev.payload?.tool;
    const lat = ev.payload?.latency_ms;
    if (typeof tool !== 'string' || !tool || typeof lat !== 'number' || lat < 0) continue;
    const row = byTool.get(tool) ?? { tool, count: 0, totalMs: 0, maxMs: 0 };
    row.count += 1;
    row.totalMs += lat;
    row.maxMs = Math.max(row.maxMs, lat);
    byTool.set(tool, row);
  }
  return [...byTool.values()].sort((a, b) => b.totalMs - a.totalMs).slice(0, n);
}

// ── 未搬迁函数与类型：仍由 utils/brain.ts 实现，此处 re-export 保持投影层对外面不变 ──
export {
  loadBaselines,
  recordSample,
  baselineMeanFor,
  baselineDelta,
  playbackNarration,
  chainHit,
  chainWindowStart,
  failureChain,
  firstAnomalyIndex,
  approvalWaits,
  stepSegments,
  distributionFromHistogram,
  mergeBaselineSamples,
  topRegionShare,
  meanOfSamples,
  regionTokenBurn,
} from '../../utils/brain';

export type {
  BrainPathway,
  BrainRegion,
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
