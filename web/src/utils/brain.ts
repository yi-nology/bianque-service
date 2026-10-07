// 「诊断大脑」纯逻辑面（批次一百三十五一期 / 一百五十二二期的细化迭代，参考用户 evolve
// 观测台设计纪律）：编码纪律=填充色是解剖分组（身份），半径+光晕是活跃度量级；
// 状态走外环通道（红环=异常、琥珀环=待决）不侵占身份色——一期「刻意不画状态色」
// 升格为「状态只上环」：失败会话和成功会话的脑图必须一眼可辨（排障第一入口）。
// 布局常量固定，禁缩放平移（滚轮抢页面滚动）。事件类型→脑区映射见 REGION_DEFS，
// 调度通路→连线见 PATHWAYS（宽度=流量）；基线对比=本机同类会话分布的本地样本。
import type { WireEvent } from '../types/domain';
import { lsGetJSON, lsSetJSON } from './localStorage';

export interface BrainRegion {
  key: string;
  label: string;
  group: '输入感知' | '决策中枢' | '记忆' | '执行运动' | '语言输出';
  x: number; // SVG 布局常量（viewBox 720x400，人脑矢状面示意位）
  y: number;
  types: string[]; // 精确事件类型
  prefixes?: string[]; // 前缀匹配（如 memory_*）
}

export const REGION_DEFS: BrainRegion[] = [
  { key: 'thalamus', label: '丘脑·意图路由', group: '输入感知', x: 360, y: 200, types: ['intent_routed', 'user_input', 'clarify_asked', 'queue_abandoned', 'queue_removed'] },
  { key: 'amygdala', label: '杏仁核·告警守卫', group: '输入感知', x: 330, y: 320, types: ['alert_received', 'dispatch_denied', 'session_cancel_requested'] },
  { key: 'prefrontal', label: '前额叶·调度', group: '决策中枢', x: 150, y: 80, types: ['step_started', 'session_created', 'session_finished', 'todo_updated', 'chain_triggered', 'chain_node', 'chain_condition', 'chain_parallel'] },
  { key: 'basal', label: '基底节·审批门', group: '决策中枢', x: 390, y: 110, types: ['approval_requested', 'approval_decided', 'approval_expired', 'chain_gate_requested', 'operation_audited', 'chain_execute_blocked'] },
  { key: 'orbitofrontal', label: '眶额叶·结论合议', group: '决策中枢', x: 560, y: 120, types: ['verdict_judged', 'report_validated', 'report_violation', 'report_superseded'] },
  { key: 'prospective', label: '前瞻·目标驻留', group: '决策中枢', x: 480, y: 44, types: ['goal_set', 'goal_verified', 'goal_completed'] },
  { key: 'hippocampus', label: '海马·记忆召回', group: '记忆', x: 240, y: 292, types: ['memory_recalled', 'context_composition', 'history_compacted'], prefixes: ['memory_'] },
  { key: 'cerebellum', label: '小脑·工具 MCP', group: '执行运动', x: 600, y: 300, types: ['tool_call', 'tool_result', 'remediation_executed', 'execution_dryrun', 'execution_degraded', 'execution_result', 'execution_error', 'tool_pairing_leak', 'mcp_pool_error', 'credential_used', 'artifact_registered'] },
  { key: 'language', label: '语言区·思维与报告', group: '语言输出', x: 104, y: 196, types: ['reasoning', 'text', 'reasoning_delta', 'text_delta', 'report_delta', 'step_finished', 'llm_usage', 'notify_skipped'] },
];

export const GROUP_COLORS: Record<BrainRegion['group'], string> = {
  输入感知: '#1677ff',
  决策中枢: '#722ed1',
  记忆: '#13c2c2',
  执行运动: '#fa8c16',
  语言输出: '#52c41a',
};

// 状态外环（批次一百五十二）：红=窗内有 error 级事件/环节失败；琥珀=审批提请未决。
// 颜色只上环不侵填充——解剖身份色纪律保持单源。
export const STATUS_COLORS = { error: '#ff4d4f', waiting: '#faad14' } as const;

export function regionOf(type: string): BrainRegion | null {
  for (const r of REGION_DEFS) {
    if (r.types.includes(type)) return r;
    if (r.prefixes?.some((p) => type.startsWith(p))) return r;
  }
  return null;
}

// ── 调度通路族谱（批次一百五十二）：丘脑投射线一期只有一条 boolean 线，二期扩成
// 固定解剖通路组——「调度中枢为枢纽的放射拓扑」对齐扁鹊编排形态（scheduler 派发
// 专家/审批/工具/合议），线宽=窗内流量。types 取「触发型」事件（delta 流不计宽）。
export interface BrainPathway {
  key: string;
  from: string; // REGION_DEFS.key
  to: string;
  label: string;
  types: string[];
  prefixes?: string[];
}

export const PATHWAYS: BrainPathway[] = [
  { key: 'route', from: 'thalamus', to: 'prefrontal', label: '意图路由通路', types: ['intent_routed'] },
  { key: 'alert', from: 'amygdala', to: 'prefrontal', label: '告警入口通路', types: ['alert_received'] },
  { key: 'gate', from: 'prefrontal', to: 'basal', label: '审批提请通路', types: ['approval_requested', 'chain_gate_requested'] },
  { key: 'tools', from: 'prefrontal', to: 'cerebellum', label: '工具派发通路', types: ['tool_call'] },
  { key: 'memory', from: 'prefrontal', to: 'hippocampus', label: '记忆召回通路', types: [], prefixes: ['memory_'] },
  { key: 'verdict', from: 'prefrontal', to: 'orbitofrontal', label: '结论合议通路', types: ['verdict_judged'] },
  { key: 'goal', from: 'prefrontal', to: 'prospective', label: '目标驻留通路', types: ['goal_set', 'goal_verified', 'goal_completed'] },
  { key: 'lang', from: 'prefrontal', to: 'language', label: '报告产出通路', types: ['step_finished'] },
];

export interface PathwayState {
  pathway: BrainPathway;
  count: number;
  intensity: number; // 0~1（sqrt 归一到窗内最忙通路；0=未点亮）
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

export interface RegionActivity {
  region: BrainRegion;
  count: number;
  magnitude: number; // 0~1（sqrt 归一：低活跃也有可见半径，高活跃不突变）
  recent: WireEvent[]; // 窗内最近 5 条（悬停摘要）
  lastIndex: number; // 窗内最后一次活动的下标（未活动=-1；呼吸判定用）
}

const RECENT_CAP = 5;

// regionActivities 事件窗（cutoff 前的切片）→ 各脑区活跃度。无事件的脑区 magnitude=0
// （仍渲染解剖位，灰环——脑图是解剖结构不是热力图，区域恒在）。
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

// ── 状态外环判定（批次一百五十二）──────────────────────────────────────────────
export type RegionStatus = 'normal' | 'error' | 'waiting';

export interface RegionState {
  status: RegionStatus;
  breathing: boolean; // 窗尾仍在活动（回放/运行中的「刚发射」语义）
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

// ── 脑区聚合统计（批次一百五十二详情卡指标条）──────────────────────────────────
export interface RegionStats {
  count: number;
  errors: number;
  byType: { type: string; count: number }[]; // 计数降序
  firstAt?: string;
  lastAt?: string;
  latencySum?: number; // tool_result latency_ms 合计（仅小脑有值）
  latencyCount?: number;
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

// ── 基线对比（批次一百五十二）：同类会话（按意图 target 分桶）脑区分布的本地样本。
// 纯 localStorage——不进后端、不跨浏览器；样本 <3 不出基线（免得两条会话就敢叫「正常」）。
export interface BaselineSample {
  sid: string;
  dist: number[]; // 与 REGION_DEFS 对齐的原始计数
}

const BASELINE_KEY = 'bq_brain_baseline_v1';
const BASELINE_CAP = 20; // 每桶保留最近 20 个样本
const BASELINE_MIN = 3; // 样本达到 3 才出均值

export function regionDistribution(events: WireEvent[]): number[] {
  const dist = REGION_DEFS.map(() => 0);
  for (const ev of events) {
    const r = regionOf(ev.type);
    if (r) dist[REGION_DEFS.indexOf(r)] += 1;
  }
  return dist;
}

export function loadBaselines(): Record<string, BaselineSample[]> {
  const parsed = lsGetJSON(BASELINE_KEY);
  if (typeof parsed !== 'object' || parsed === null) return {};
  return parsed as Record<string, BaselineSample[]>;
}

// recordSample 按会话 id upsert（同会话反复打开抽屉不重复累积），超容量丢最旧；
// 返回该桶当前样本数与均值（不足 BASELINE_MIN 时 mean=null）。
export function recordSample(
  label: string,
  sid: string,
  dist: number[],
): { samples: number; mean: number[] | null } {
  const all = loadBaselines();
  const bucket = (all[label] ?? []).filter((s) => s.sid !== sid);
  bucket.push({ sid, dist });
  const trimmed = bucket.slice(-BASELINE_CAP);
  all[label] = trimmed;
  lsSetJSON(BASELINE_KEY, all);
  if (trimmed.length < BASELINE_MIN) return { samples: trimmed.length, mean: null };
  const mean = REGION_DEFS.map((_, i) => trimmed.reduce((s, x) => s + (x.dist[i] ?? 0), 0) / trimmed.length);
  return { samples: trimmed.length, mean };
}

// baselineMeanFor 只读历史桶均值（不写样本；详情卡打开时往期对比用）。
export function baselineMeanFor(label: string): { samples: number; mean: number[] | null } {
  const bucket = loadBaselines()[label];
  if (!bucket || bucket.length < BASELINE_MIN) return { samples: bucket?.length ?? 0, mean: null };
  return {
    samples: bucket.length,
    mean: REGION_DEFS.map((_, i) => bucket.reduce((s, x) => s + (x.dist[i] ?? 0), 0) / bucket.length),
  };
}

// baselineDelta 本区占比相对基线占比的偏差（百分数；基线占比为 0 且本次也有量 → null，
// 不硬造无穷大）。正=比同类会话更忙。
export function baselineDelta(count: number, total: number, mean: number[] | null, regionIndex: number): number | null {
  if (!mean || total === 0) return null;
  const meanTotal = mean.reduce((s, x) => s + x, 0);
  if (meanTotal === 0) return null;
  const share = count / total;
  const meanShare = (mean[regionIndex] ?? 0) / meanTotal;
  if (meanShare === 0) return null;
  return Math.round(((share - meanShare) / meanShare) * 100);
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
    // 真实载荷两态（215 实弹对拍核实）：正常收尾 {status} / 失败收尾 {error}；reason=旧字段兜底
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
