// 瀑布时序投影（批次五百五十六 P3-b task-4c1）。
//
// 本文件承 utils/waterfall.ts 的 buildWaterfall / cutoffForTimeMs / fmtDur / utcHMS /
// timeTicks 实现体（**搬移，非重写**——下方函数体逐字来自旧文件，只有 import 路径
// 变化；旧模块 utils/waterfall.ts 保留常量 WF_DENSITY_BUCKETS/WF_LANES_MAX 与同名
// 转调壳，调用点零改动）。
// 事件窗 → 墙钟时间轴瀑布模型：环节章回=行（lane，长度=时长占比、状态着色）、审批等待=
// 琥珀 span、链节=红旗标（判据与脑图红线单源 chainHit/chainWindowStart）、全部事件=
// 背景密度带。确定性派生、零后端、零 LLM——AI 叙述管「为什么」，这张图管「什么时候」。
// 纪律沿用 brain.ts：渲染层（BrainView）只画不算；时戳一律 Date.parse(occurred_at)，
// 解析失败的事件不进模型（显式跳过，不拿 NaN 当时刻）。
// 等价性判据 = 本目录 waterfall.golden.json（搬迁前旧实现固化的输出快照）。
import type { WireEvent } from '../../types/domain';
import {
  approvalWaits,
  chainHit,
  CHAIN_LABELS,
  chainWindowStart,
  regionOf,
  type StepMeta,
  stepSegments,
} from '../../utils/brain';
// 数据常量（WF_DENSITY_BUCKETS/WF_LANES_MAX）随派生函数一起驻本层——投影直接消费它们。
// 旧模块 utils/waterfall.ts 从本层 re-export 保持对外路径不变（且不再互引，解除 4c1 的常量⇄函数循环依赖）。
export const WF_DENSITY_BUCKETS = 60;
export const WF_LANES_MAX = 16; // 章回上限沿用二百二十七纪律（超出注记「其余 N 章」）

export interface WaterfallLane {
  stepId: number;
  slug: string;
  status: string;
  startMs: number;
  endMs: number;
  count: number; // 窗内该环节带时戳事件数（悬停读数）
  anomaly: boolean; // 有链节落在该环节（行尾红旗）
}

export interface WaterfallMark {
  timeMs: number;
  index: number; // 窗内下标（点击联动 scrubber 用）
  stepId: number | null;
  label: string; // CHAIN_LABELS 话术（未收录回落类型字面）
}

export interface WaterfallApproval {
  startMs: number;
  endMs: number;
  waitMs: number;
  pending: boolean;
  riskLevel: string;
}

export interface WaterfallModel {
  t0: number;
  t1: number;
  spanMs: number;
  lanes: WaterfallLane[]; // startMs 升序，≤WF_LANES_MAX（全量条数=lanesTotal）
  lanesTotal: number;
  marks: WaterfallMark[]; // 末轮窗内时序（与脑图红线同判据、同轮次边界）
  approvals: WaterfallApproval[];
  pendingApprovals: number;
  density: number[]; // WF_DENSITY_BUCKETS 桶，归一 0..1
}

// buildWaterfall 事件窗 → 瀑布模型；窗空/全窗无有效时戳=null（渲染层不出图）。
export function buildWaterfall(events: WireEvent[], cutoff: number, steps: StepMeta[]): WaterfallModel | null {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  if (window.length === 0) return null;
  const ts: (number | null)[] = window.map((ev) => {
    const v = Date.parse(ev.occurred_at);
    return Number.isNaN(v) ? null : v;
  });
  const timed = ts.filter((v): v is number => v !== null);
  if (timed.length === 0) return null;
  let t0 = Infinity;
  let t1 = -Infinity;
  for (const v of timed) {
    if (v < t0) t0 = v;
    if (v > t1) t1 = v;
  }

  // 链节旗标（末轮窗内，判据与 failureChain 单源）
  const start = chainWindowStart(window);
  const marks: WaterfallMark[] = [];
  for (let i = start; i < window.length; i++) {
    const t = ts[i];
    if (t === null || !chainHit(window[i])) continue;
    // 与脑图红线同集：failureChain 只收有解剖位的链节，旗标不画无位事件——
    // 两处异常计数必须一致，否则「旗标数≠红线跳数」自相矛盾
    if (!regionOf(window[i].type)) continue;
    const sid = window[i].step_id;
    marks.push({
      timeMs: t,
      index: i,
      stepId: typeof sid === 'number' && Number.isFinite(sid) ? sid : null,
      label: CHAIN_LABELS[window[i].type] ?? window[i].type,
    });
  }

  // 环节 lane：窗内该 step_id 的首尾带时戳事件
  const segs = stepSegments(events, cutoff, steps);
  const segBy = new Map<number, (typeof segs)[number]>();
  for (const s of segs) segBy.set(s.stepId, s);
  const laneBy = new Map<number, WaterfallLane>();
  window.forEach((ev, i) => {
    const t = ts[i];
    if (t === null || typeof ev.step_id !== 'number' || !Number.isFinite(ev.step_id)) return;
    const seg = segBy.get(ev.step_id);
    if (!seg) return;
    let lane = laneBy.get(ev.step_id);
    if (!lane) {
      lane = { stepId: ev.step_id, slug: seg.slug, status: seg.status, startMs: t, endMs: t, count: 0, anomaly: false };
      laneBy.set(ev.step_id, lane);
    }
    if (t < lane.startMs) lane.startMs = t;
    if (t > lane.endMs) lane.endMs = t;
    lane.count += 1;
  });
  for (const m of marks) {
    const lane = m.stepId !== null ? laneBy.get(m.stepId) : undefined;
    if (lane) lane.anomaly = true;
  }
  const lanesAll = [...laneBy.values()].sort((a, b) => a.startMs - b.startMs);

  // 审批等待 span：时戳解析失败/零等待不成条（不画假时长）；未决单按 approvalWaits
  // 封顶规则到「现在/窗尾」——轴尾随之延伸（「还在等」不被窗尾事件时刻裁掉）。
  const waits = approvalWaits(events, cutoff, Date.now());
  const approvals: WaterfallApproval[] = [];
  for (const w of waits.waits) {
    const v = Date.parse(w.requestedAt);
    if (Number.isNaN(v) || w.waitMs <= 0) continue;
    approvals.push({ startMs: v, endMs: v + w.waitMs, waitMs: w.waitMs, pending: w.pending, riskLevel: w.riskLevel });
  }
  for (const a of approvals) if (a.endMs > t1) t1 = a.endMs;

  // 密度带：t0..t1 等分桶计数归一（零时长窗全落首桶）
  const spanMs = Math.max(0, t1 - t0);
  const buckets = new Array<number>(WF_DENSITY_BUCKETS).fill(0);
  for (const t of timed) {
    const b = spanMs > 0 ? Math.min(WF_DENSITY_BUCKETS - 1, Math.floor(((t - t0) / spanMs) * WF_DENSITY_BUCKETS)) : 0;
    buckets[b] += 1;
  }
  const maxB = Math.max(1, ...buckets);

  return {
    t0,
    t1,
    spanMs,
    lanes: lanesAll.slice(0, WF_LANES_MAX),
    lanesTotal: lanesAll.length,
    marks,
    approvals,
    pendingApprovals: waits.pendingCount,
    density: buckets.map((c) => c / maxB),
  };
}

// cutoffForTimeMs 点击时刻 → scrubber cutoff（该时刻起第一个带时戳事件的序号；
// 超窗尾=全量）。线性扫窗（≤1000 条，点击频率个位数）够用且可测。
export function cutoffForTimeMs(events: WireEvent[], ms: number): number {
  for (let i = 0; i < events.length; i++) {
    const v = Date.parse(events[i].occurred_at);
    if (!Number.isNaN(v) && v >= ms) return i + 1;
  }
  return events.length;
}

// fmtDur 等待/时长人话（60000→「1min0s」，59000→「59s」，3661000→「1h1m」）。
// 二百三十一从 BrainView 局部提为单源（瀑布轴标注与大脑文本行共用）。
export function fmtDur(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s >= 3600) return `${Math.floor(s / 3600)}h${Math.floor((s % 3600) / 60)}m`;
  if (s >= 60) return `${Math.floor(s / 60)}min${s % 60}s`;
  return `${s}s`;
}

// utcHMS 时刻轴标：与事件 occurred_at.slice(11,19) 同口径（UTC 时分秒，勿混本地钟）。
export function utcHMS(ms: number): string {
  return new Date(ms).toISOString().slice(11, 19);
}

const TICK_STEPS_MS = [
  1_000, 2_000, 5_000, 10_000, 15_000, 30_000,
  60_000, 120_000, 300_000, 600_000, 900_000, 1_800_000,
  3_600_000, 10_800_000, 21_600_000, 43_200_000, 86_400_000,
];

// timeTicks 网格刻度：取「整窗 ≤6 根」的最小步长（会话从秒级到跨天都落在这个档位表）。
export function timeTicks(t0: number, t1: number): number[] {
  const span = Math.max(0, t1 - t0);
  if (span <= 0) return [t0];
  let step = TICK_STEPS_MS[TICK_STEPS_MS.length - 1];
  for (const s of TICK_STEPS_MS) {
    if (span / s <= 6) {
      step = s;
      break;
    }
  }
  const first = Math.ceil(t0 / step) * step;
  const out: number[] = [];
  for (let v = first; v <= t1 && out.length <= 8; v += step) out.push(v);
  return out;
}
