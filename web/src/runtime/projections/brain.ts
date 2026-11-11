// 大脑观测台派生投影（批次五百五十六 P3-b task-4c2a+4c2b 收官）。
//
// 本文件承 utils/brain.ts **全量**实现体（31 个派生函数 + 9 个数据常量 + 全部类型，
// **搬移非重写**——函数体/常量值逐字来自旧文件，只有 import 路径变化）。旧模块
// utils/brain.ts 变为纯 re-export 壳（对外路径/名字不变 ⇒ 调用点零改动）。
//
// 常量随函数同层驻本层（它们是 brain 域数据，且被本层函数直接消费）——
// 这同时解除了 4c2a 的「projections import utils 常量 ⇄ utils re-export projections
// 函数」值级 ESM 环：本层不再 import utils/brain，依赖单向 utils/brain → projections。
//
// 事件窗 → 脑区活跃度/状态环/通路流量/盲区/异常判定/聚合统计/事件卡文本/代谢/
// 工具时延/回放叙述/病灶链/审批等待/环节章回/基线等确定性派生。零 LLM、零编造。
// 等价性判据：4c2a 批 15 函数 = 本目录 brain.golden.json（搬迁前旧实现固化）；
// 4c2b 批（常量 + 链路/回放/基线函数）由 byte-identity（与搬迁前逐字 diff 一致）+
// utils/brain.test.ts 经 re-export 壳的直接值断言覆盖。

import type { WireEvent } from '../../types/domain';
import { lsGetJSON, lsSetJSON } from '../../utils/localStorage';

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
  { key: 'cerebellum', label: '小脑·工具 MCP', group: '执行运动', x: 600, y: 300, types: ['tool_call', 'tool_result', 'remediation_executed', 'execution_dryrun', 'execution_degraded', 'execution_result', 'execution_error', 'tool_pairing_leak', 'mcp_pool_error', 'credential_used', 'artifact_registered', 'nowait_blocked'] },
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

// TYPE_NOUN 事件类型名词短语（详情卡分组头人话化）：与 EVENT_VERB 分工——verb 是
// 「此刻正在干什么」的进行体（读出条），noun 是「这一组是什么」的名词（分组头），
// 不混用。未收录类型回落类型字面（分组头仍是精确 type，不硬造）。
export const TYPE_NOUN: Record<string, string> = {
  user_input: '用户输入',
  session_created: '会话创建',
  turn_started: '轮次开始',
  turn_ended: '轮次收口',
  intent_routed: '意图路由',
  clarify_asked: '追问澄清',
  alert_received: '告警接入',
  dispatch_denied: '派发被拒',
  session_cancel_requested: '取消请求',
  queue_abandoned: '队列弃单',
  queue_removed: '队列移除',
  step_started: '环节开始',
  step_finished: '环节收口',
  session_finished: '会话收尾',
  todo_updated: '待办更新',
  chain_triggered: '链触发',
  chain_node: '链节点',
  chain_condition: '链条件',
  chain_parallel: '链并行',
  approval_requested: '审批提请',
  approval_decided: '审批裁决',
  approval_expired: '审批超时',
  chain_gate_requested: '链闸提请',
  operation_audited: '操作审计',
  chain_execute_blocked: '执行被拦',
  verdict_judged: '合议裁决',
  report_validated: '报告过检',
  report_violation: '报告被质量门拦截',
  report_superseded: '报告被取代',
  goal_set: '目标设定',
  goal_verified: '目标核验',
  goal_completed: '目标达成',
  memory_recalled: '记忆召回',
  context_composition: '上下文装配',
  history_compacted: '历史压缩',
  tool_call: '工具调用',
  tool_result: '工具返回',
  remediation_executed: '修复执行',
  execution_dryrun: '演练执行',
  execution_degraded: '执行降级',
  execution_result: '受审执行结果',
  execution_error: '受审执行失败',
  tool_pairing_leak: '配对泄漏',
  mcp_pool_error: 'MCP 池故障',
  credential_used: '凭证使用',
  artifact_registered: '产物登记',
  reasoning: '思考',
  text: '输出',
  reasoning_delta: '流式思考分片',
  text_delta: '流式输出分片',
  report_delta: '报告分片',
  llm_usage: '模型记账',
  notify_skipped: '通知跳过',
};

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
export const BASELINE_MIN = 3; // 样本达到 3 才出均值（图例「基线(n/3样)」提示用）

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

// ── 过程读出（易用性轮）：回放/拖动到任一帧，派生一句「当前处境」人话——回答
// 「它正在干什么」，而非只报 reasoning/tool_result 这类事件字面。确定性词表派生，
// 零 LLM；宁短勿噪：词表未收录的类型不硬造动词（只有环节+计数部分，全无则 null，
// 读出条回落 eventCardText 原样）。
export const EVENT_VERB: Record<string, string> = {
  user_input: '收到输入',
  session_created: '会话创建',
  turn_started: '轮次开始',
  turn_ended: '轮次收口',
  intent_routed: '意图路由',
  clarify_asked: '追问澄清',
  alert_received: '收到告警',
  step_started: '环节开始',
  step_finished: '环节收口',
  reasoning: '正在思考',
  text: '正在输出',
  tool_call: '调用工具',
  tool_result: '收到工具结果',
  approval_requested: '提请审批',
  approval_decided: '审批已决',
  approval_expired: '审批超时',
  session_finished: '会话收尾',
  memory_recalled: '召回记忆',
  todo_updated: '更新待办',
  llm_usage: '模型调用记账',
  verdict_judged: '合议裁决',
  report_validated: '报告通过校验',
  report_violation: '报告被质量门拦截',
  execution_result: '受审执行完成',
  execution_error: '受审执行失败',
};

// playbackNarration 当前帧处境句：「第 3 环 · ask-ops · 正在思考 · 工具×2 · 思考×4」。
// 环节部分来自 stepSegments（第 N 环=窗内首次出现序），计数=当前环节截至 cutoff 的
// tool_call/reasoning 条数；无 step_id 的帧（会话开头/输入）只有动词部分。
// 结构化返回：jumpCutoff=本章首事件下标+1（读出条点处境句跳回章首；无环节=null）。
export interface PlaybackReadout {
  text: string;
  jumpCutoff: number | null;
}

export function playbackNarration(events: WireEvent[], cutoff: number, steps: StepMeta[]): PlaybackReadout | null {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  if (window.length === 0) return null;
  const cur = window[window.length - 1];
  const parts: string[] = [];
  let jumpCutoff: number | null = null;
  if (typeof cur.step_id === 'number' && Number.isFinite(cur.step_id)) {
    const segs = stepSegments(events, cutoff, steps);
    const si = segs.findIndex((s) => s.stepId === cur.step_id);
    if (si >= 0) {
      parts.push(`第${si + 1}环 · ${segs[si].slug.split('/').pop()}`);
      jumpCutoff = segs[si].startIndex + 1;
    }
    let tools = 0;
    let thinks = 0;
    for (const ev of window) {
      if (ev.step_id !== cur.step_id) continue;
      if (ev.type === 'tool_call') tools += 1;
      else if (ev.type === 'reasoning') thinks += 1;
    }
    const verb = EVENT_VERB[cur.type];
    if (verb) parts.push(verb);
    if (tools > 0) parts.push(`工具×${tools}`);
    if (thinks > 0) parts.push(`思考×${thinks}`);
  } else {
    const verb = EVENT_VERB[cur.type];
    if (verb) parts.push(verb);
  }
  return parts.length > 0 ? { text: parts.join(' · '), jumpCutoff } : null;
}

// expandableText 详情卡可展开正文：reasoning/text 快照的 payload.text（服务端
// CapReasoning=16000 字符内完整可得）——eventCardText 只给 80 字摘要，展开才读得到
// 「它刚才在想什么」。其余类型 null（不渲染展开钮）。
export function expandableText(ev: WireEvent): string | null {
  if (ev.type !== 'reasoning' && ev.type !== 'text') return null;
  const t = ev.payload?.text;
  return typeof t === 'string' && t.length > 0 ? t : null;
}

// ── 病灶链（批次二百二十二 P0，评估报告拍板项）：失败会话的确定性归因叙事——
// error 级事件/环节失败按窗内时序串成传导链（模板话术，不引 LLM），脑图上病灶区
// 描红连线、非病灶区压暗；「跳到第一处异常」直接落scrubber 到根因现场。
export interface ChainHop {
  regionKey: string;
  type: string;
  label: string; // 人话短语（词表见 CHAIN_LABELS）
  time: string;
  index: number; // 窗内下标——「跳到本节」回放落点
}

// ChainGroup 相邻同区同话术聚合（「工具报错 ×3」比逐条罗列可读）——narrative 由它拼出，
// 详情行渲染成可点击 chip（点击回放轴落到组首链节）。
export interface ChainGroup {
  short: string; // 「小脑·工具报错」
  count: number;
  firstIndex: number; // 组内首链事件窗内下标（chip 点击落点）
  time: string; // 组首链节时刻（悬停读数）
}

export interface FailureChain {
  hops: ChainHop[]; // 窗内时序（未聚合）
  regions: string[]; // 去重保序——红线连线顺序
  groups: ChainGroup[]; // 相邻同型聚合——话术与可点击 chip 的共同源
  narrative: string; // 「小脑·工具报错 ×2 → 前额叶·环节收口失败 → 会话终止」
  firstIndex: number; // 窗内第一个链事件下标——「第一处异常」按钮与红线同起点（对齐修复）
  lastIndex: number; // 窗内最后一个链事件下标
}

// 链话术词表：按事件类型的确定性短语；未收录类型回落事件类型字面。
// 导出=批次二百三十一瀑布图旗标共用话术（「时间线上这点叫什么」与红线单源）。
export const CHAIN_LABELS: Record<string, string> = {
  execution_error: '受审执行失败',
  tool_result: '工具报错',
  mcp_pool_error: 'MCP 池故障',
  tool_pairing_leak: '工具配对泄漏',
  dispatch_denied: '派发被拒',
  report_violation: '报告质量门拦截',
  report_superseded: '报告被取代',
  chain_execute_blocked: '执行被拦降级',
  step_finished: '环节收口失败',
  session_finished: '会话终止',
  nowait_blocked: '工具层拒绝阻塞等待',
};

// warn 级高信号链节（二百二十七）：155 批对拍实证「正常链路 error 级几乎不发布」，
// 只收 error 会让失败会话的链常只剩终止一节（真机 sess-1008-sfqyvpag 实证：眶额叶
// report_violation 在场却没进链）。这四类按类型收录（不问 level）——有损/拦截/降级
// 本身就是病灶语音。
export const CHAIN_WARN_TYPES = new Set(['report_violation', 'execution_degraded', 'chain_execute_blocked', 'notify_skipped', 'nowait_blocked']);

// chainHit 单链节判据（error 级/失败收口 ∪ warn 高信号 ∪ 失败收尾）——failureChain
// 与瀑布图异常旗标（二百三十一）共用，判据只此一处。
export function chainHit(ev: WireEvent): boolean {
  if (eventIsAnomaly(ev)) return true;
  if (CHAIN_WARN_TYPES.has(ev.type)) return true;
  return ev.type === 'session_finished' && typeof ev.payload?.error === 'string' && !!ev.payload.error;
}

// chainWindowStart 末轮锚点（二百二十七纪律）：链/旗标都只看最后一个轮次
// （user_input/session_created 锚之后），跨轮串因果是假线。
export function chainWindowStart(window: WireEvent[]): number {
  for (let i = window.length - 1; i >= 0; i--) {
    if (window[i].type === 'user_input' || window[i].type === 'session_created') return i;
  }
  return 0;
}

// regionShortLabel 「小脑·工具 MCP」→「小脑」（话术/环节章用短名）。
export function regionShortLabel(key: string): string {
  const r = REGION_DEFS.find((x) => x.key === key);
  return r ? r.label.split('·')[0] : key;
}

export function failureChain(events: WireEvent[], cutoff: number): FailureChain | null {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  // 末轮限制（二百二十七）：链只看最后一个轮次（user_input/session_created 锚之后）——
  // 跨轮串线会把第 1 轮的工具报错和第 3 轮的失败连成因果假线；排障问的是「这一轮为什么失败」。
  const start = chainWindowStart(window);
  const hops: ChainHop[] = [];
  let firstIndex = -1;
  let lastIndex = -1;
  window.forEach((ev, i) => {
    if (i < start) return;
    // 判据单源化（二百三十一）：chainHit=error/失败收口 ∪ warn 高信号 ∪ 失败收尾
    if (!chainHit(ev)) return;
    const region = regionOf(ev.type);
    if (!region) return;
    if (firstIndex < 0) firstIndex = i;
    lastIndex = i;
    hops.push({
      regionKey: region.key,
      type: ev.type,
      label: CHAIN_LABELS[ev.type] ?? ev.type,
      time: ev.occurred_at?.slice(11, 19) ?? '',
      index: i,
    });
  });
  if (hops.length === 0) return null;
  const regions: string[] = [];
  for (const h of hops) if (!regions.includes(h.regionKey)) regions.push(h.regionKey);
  // 相邻同区同话术聚合 ×N（「工具报错 ×3」比逐条罗列可读）——组首下标/时刻随行，
  // 话术（narrative）与可点击 chip 同源不漂
  const groups: ChainGroup[] = [];
  for (const h of hops) {
    const short = `${regionShortLabel(h.regionKey)}·${h.label}`;
    const last = groups[groups.length - 1];
    if (last && last.short === short) last.count += 1;
    else groups.push({ short, count: 1, firstIndex: h.index, time: h.time });
  }
  const parts = groups.map((g) => (g.count > 1 ? `${g.short} ×${g.count}` : g.short));
  return { hops, regions, groups, narrative: parts.join(' → '), firstIndex, lastIndex };
}

// firstAnomalyIndex 窗内首个异常事件下标（无异常=-1）——「跳到第一处异常」落点。
export function firstAnomalyIndex(events: WireEvent[], cutoff: number): number {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  for (let i = 0; i < window.length; i++) {
    if (eventIsAnomaly(window[i])) return i;
  }
  return -1;
}

// ── 代谢面板（批次二百二十二 P1）：llm_usage 按 agent 聚合 token/时长——「谁在烧
// token」。真实载荷键（usage.go 实证）：agent/model/prompt_tokens/completion_tokens/
// cached_tokens/reasoning_tokens/duration_ms/[cost_usd]。不塞解剖位（llm_usage 全落
// 语言区，按脑区归因会失真），独立面板呈现。
export interface MetabolismRow {
  agent: string;
  model: string;
  calls: number;
  prompt: number;
  completion: number;
  cached: number;
  reasoning: number;
  durationMs: number;
  costUsd: number;
}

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

// ── 审批等待量化（批次二百二十二 P1）：approval_requested/decided 载荷两端都带
// approval_id（plan.go 实证）——窗内精确配对出每单等待时长；未决单按 nowMs（运行中）
// 或窗尾时间（终态会话，等待被会话终局封顶）计。批 214「十九分钟无人批」这类痛在
// 基底节环上直接变数字。
export interface ApprovalWait {
  approvalId: string;
  requestedAt: string;
  waitMs: number;
  pending: boolean;
  riskLevel: string;
}

export interface ApprovalWaitSummary {
  waits: ApprovalWait[];
  pendingCount: number;
  pendingMaxMs: number;
  totalMs: number;
}

export function approvalWaits(events: WireEvent[], cutoff: number, nowMs: number): ApprovalWaitSummary {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const empty: ApprovalWaitSummary = { waits: [], pendingCount: 0, pendingMaxMs: 0, totalMs: 0 };
  if (window.length === 0) return empty;
  const at = (ev: WireEvent): number => Date.parse(ev.occurred_at) || 0;
  // 未决等待的封顶时钟（二百二十七回放时轴修正）：
  // ①窗尾是收尾事件=终态会话，等待不再增长→收尾时刻；
  // ②窗到达实时边（cutoff=全量）且未终局→现实时钟（实况观看，等待在增长）；
  // ③中途回放（cutoff<全量）→回放切点时刻——三天前的会话拖到审批帧只显示当时等待，
  //   不再用现实时钟夸大（此前②③不分=回放轴错位）。
  const tail = window[window.length - 1];
  let capMs: number;
  if (tail.type === 'session_finished') {
    capMs = at(tail);
  } else if (cutoff >= events.length) {
    capMs = Math.max(at(tail), nowMs);
  } else {
    capMs = at(tail);
  }
  const open = new Map<string, { at: number; time: string; risk: string }>();
  const waits: ApprovalWait[] = [];
  for (const ev of window) {
    const raw = ev.payload?.approval_id;
    const id = typeof raw === 'string' && raw ? raw : '';
    if (!id) continue;
    if (ev.type === 'approval_requested') {
      open.set(id, { at: at(ev), time: ev.occurred_at, risk: typeof ev.payload?.risk_level === 'string' ? ev.payload.risk_level : '' });
    } else if ((ev.type === 'approval_decided' || ev.type === 'approval_expired') && open.has(id)) {
      const t0 = open.get(id)!;
      open.delete(id);
      waits.push({ approvalId: id, requestedAt: t0.time, waitMs: Math.max(0, at(ev) - t0.at), pending: false, riskLevel: t0.risk });
    }
  }
  for (const [, t0] of open) {
    waits.push({ approvalId: '', requestedAt: t0.time, waitMs: Math.max(0, capMs - t0.at), pending: true, riskLevel: t0.risk });
  }
  const pending = waits.filter((w) => w.pending);
  return {
    waits,
    pendingCount: pending.length,
    pendingMaxMs: pending.reduce((m, w) => Math.max(m, w.waitMs), 0),
    totalMs: waits.reduce((s, w) => s + w.waitMs, 0),
  };
}

// ── 工具时延 top-N（批次二百二十二 P1）：小脑详情卡从「合计」升级「按工具」——
// tool_result 载荷 tool+latency_ms（生产实弹全量在），按合计时延降序。
export interface ToolLatency {
  tool: string;
  count: number;
  totalMs: number;
  maxMs: number;
}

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

// ── 环节章回（批次二百二十二 P1）：事件带 step_id、StepView 有 slug/status——
// scrubber 上方章节条把回放从「第 837 条事件」变成「第 3 环在思考」。
export interface StepMeta {
  id: number;
  agent_slug: string;
  status: string;
}

export interface StepSegment {
  stepId: number;
  slug: string;
  status: string;
  startIndex: number; // 窗内首事件下标（含）
  endIndex: number; // 窗内末事件下标（含）
}

export function stepSegments(events: WireEvent[], cutoff: number, steps: StepMeta[]): StepSegment[] {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const byId = new Map<number, StepSegment>();
  const order: number[] = [];
  window.forEach((ev, i) => {
    const sid = ev.step_id;
    if (typeof sid !== 'number' || !Number.isFinite(sid)) return;
    const seg = byId.get(sid);
    if (seg) {
      seg.endIndex = i;
    } else {
      const meta = steps.find((s) => s.id === sid);
      byId.set(sid, {
        stepId: sid,
        slug: meta?.agent_slug || `#${sid}`,
        status: meta?.status ?? '',
        startIndex: i,
        endIndex: i,
      });
      order.push(sid);
    }
  });
  return order.map((id) => byId.get(id)!);
}

// ── 直方图→脑区分布（批次二百二十三 P2 参照系）：同类对比/总览科室脑区共用——
// 后端只回 {type: count}（GROUP BY type，脑区映射单源仍在本文件），前端映射成
// REGION_DEFS 对齐分布（未分区类型不计入=分布对比只比有区部分）。
export function distributionFromHistogram(counts: Record<string, number>): number[] {
  const dist = REGION_DEFS.map(() => 0);
  for (const [type, n] of Object.entries(counts)) {
    const r = regionOf(type);
    if (r) dist[REGION_DEFS.indexOf(r)] += n;
  }
  return dist;
}

// ── 基线云同步（批次二百二十三，P2 参照系）：本地 localStorage 桶与服务端桶按
// session_id 去重合并（服务端序为权威，本地独有样本殿后）——换浏览器不再归零。
export function mergeBaselineSamples(
  local: BaselineSample[],
  server: { session_id: string; dist: number[] }[],
  cap = BASELINE_CAP,
): BaselineSample[] {
  const serverSids = new Set(server.map((s) => s.session_id));
  const localOnly = local.filter((s) => !serverSids.has(s.sid));
  return [...server.map((s) => ({ sid: s.session_id, dist: s.dist })), ...localOnly].slice(-cap);
}

// topRegionShare 分布的 top 脑区（key+短名+占比百分数）——同类失败对比行「病灶 top」。
export function topRegionShare(dist: number[]): { key: string; label: string; share: number } | null {
  const total = dist.reduce((a, b) => a + b, 0);
  if (total === 0) return null;
  let best = 0;
  for (let i = 1; i < dist.length; i++) if (dist[i] > dist[best]) best = i;
  return {
    key: REGION_DEFS[best].key,
    label: regionShortLabel(REGION_DEFS[best].key),
    share: Math.round((dist[best] / total) * 100),
  };
}

// meanOfSamples 样本集均值（与 REGION_DEFS 对齐；<BASELINE_MIN 不出均值=null）——
// 本地桶与服务端桶合并后的统一计算口（baselineMeanFor 的样本集参数化形态）。
export function meanOfSamples(samples: BaselineSample[]): number[] | null {
  if (samples.length < BASELINE_MIN) return null;
  return REGION_DEFS.map((_, i) => samples.reduce((s, x) => s + (x.dist[i] ?? 0), 0) / samples.length);
}

// ── regionTokenBurn 量纲二（批次二百二十四，用户拍板翻案「token 塞解剖位」）：
// llm_usage 的 token 按「环节触面」分摊——同 step_id 的非 usage 事件落在哪些解剖位，
// 该次调用烧的 token 就按各触面**事件数加权**分到那些位（二百二十七由均分改加权：
// 90% 工具事件 +1 条推理的环节不再五五开）；环节无触面/无 step_id 回落语言区（usage
// 自身解剖位）。这是归属模型不是记账事实：记账总账在 TokenBar/代谢行，此函数只为
// 「哪个解剖面在承载 token」的空间视图，切换量纲时图例明示口径。
export function regionTokenBurn(events: WireEvent[], cutoff: number): number[] {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const stepFaces = new Map<number, Map<number, number>>();
  window.forEach((ev) => {
    if (typeof ev.step_id !== 'number' || ev.type === 'llm_usage') return;
    const r = regionOf(ev.type);
    if (!r) return;
    const idx = REGION_DEFS.indexOf(r);
    const faces = stepFaces.get(ev.step_id) ?? new Map<number, number>();
    faces.set(idx, (faces.get(idx) ?? 0) + 1);
    stepFaces.set(ev.step_id, faces);
  });
  const burn = REGION_DEFS.map(() => 0);
  const langIdx = REGION_DEFS.findIndex((r) => r.key === 'language');
  window.forEach((ev) => {
    if (ev.type !== 'llm_usage') return;
    const p = ev.payload ?? {};
    const tokens =
      (typeof p.prompt_tokens === 'number' && p.prompt_tokens > 0 ? p.prompt_tokens : 0) +
      (typeof p.completion_tokens === 'number' && p.completion_tokens > 0 ? p.completion_tokens : 0);
    const faces = typeof ev.step_id === 'number' ? stepFaces.get(ev.step_id) : undefined;
    if (!faces || faces.size === 0) {
      burn[langIdx] += tokens;
      return;
    }
    const total = [...faces.values()].reduce((s, w) => s + w, 0);
    for (const [idx, w] of faces) burn[idx] += (tokens * w) / total;
  });
  return burn;
}
