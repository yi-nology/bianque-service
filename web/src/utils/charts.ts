// Report.charts 归一化：Go 侧 ChartSpec 容错解码之后的二次把关（宽容留给格式）。
// 产出判别联合 ChartSpecVM——组件只画干净数据；无有效数据的 spec 剔除（宁缺毋滥）。
// type 归一/键名回退/数值容错与 internal/engine/protocol/report.go 同语义。
import type { ChartEventVM, ChartItemVM, ChartNodeStatus, ChartNodeVM, ChartPointVM, ChartSeriesVM, ChartSpecVM } from '../types/domain';

// 图表调色板（饼图扇区/折线系列共用，按序循环）：色值单源在 styles.css 的
// --chart-c0..c7 变量层，暗/亮主题各一套——chartColor 只回传变量引用，图表自动跟随主题。
export function chartColor(i: number): string {
  return `var(--chart-c${i % 8})`;
}

// 数值容错：数字直收；字符串剥 % 与空白后转数；非有限值一律无效。
function num(v: unknown): number | null {
  if (typeof v === 'number') return Number.isFinite(v) ? v : null;
  if (typeof v === 'string') {
    const s = v.trim().replace(/%$/, '');
    if (!s) return null;
    const f = Number(s);
    return Number.isFinite(f) ? f : null;
  }
  return null;
}

function txt(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function field(o: Record<string, unknown>, keys: string[]): unknown {
  for (const k of keys) {
    if (k in o) return o[k];
  }
  return undefined;
}

function asObject(v: unknown): Record<string, unknown> | null {
  return v !== null && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
}

// 类型归一：pie/donut→pie、line/trend/timeseries→line、bar/column/histogram→bar、
// topology/architecture/deployment→topo、timeline/时间线→timeline；缺失或未知按数据
// 形态推断。判定次序即正确性："timeline" 含子串 "line"，必须先于 line 判（Go 侧
// normalizeChartType 同纪律）。
function pickKind(o: Record<string, unknown>): 'pie' | 'line' | 'bar' | 'topo' | 'timeline' | null {
  const t = txt(o.type).toLowerCase();
  if (t.includes('pie') || t.includes('donut')) return 'pie';
  if (isTimelineType(t)) return 'timeline';
  if (t.includes('line') || t.includes('trend') || t.includes('timeseries') || t.includes('time_series')) return 'line';
  if (t.includes('bar') || t.includes('column') || t.includes('histogram')) return 'bar';
  if (isTopoType(t)) return 'topo';
  const nodes = Array.isArray(o.nodes) && o.nodes.length > 0;
  const edges = Array.isArray(o.edges) && o.edges.length > 0;
  if (nodes && edges) return 'topo';
  if (Array.isArray(o.events) && o.events.length > 0) return 'timeline';
  if (Array.isArray(o.items) && o.items.length > 0) return 'pie';
  if (Array.isArray(o.series) && o.series.length > 0) return 'line';
  if (nodes) return 'topo';
  return null;
}

// isTimelineType 时间线别名：整词集合 + 含 timeline/时间线/时间轴 的包含匹配，
// 与 Go 侧 chartTypeTimeline 同语义（"时序"不归此——timeseries 历史上归 line）。
function isTimelineType(t: string): boolean {
  return ['timeline', '时间线', '时间轴', '演进', '故障演进', '大事记', 'chronology', 'milestones'].includes(t) || t.includes('timeline') || t.includes('时间线') || t.includes('时间轴');
}

// isTopoType 拓扑类别名：整词集合（graph 等意外包含词不入）+ 含 topo 的包含匹配，与 Go 侧 chartTypeTopo 同语义。
function isTopoType(t: string): boolean {
  return ['topo', 'topology', 'graph', 'arch', 'architecture', 'deployment', 'deploy', 'dependency', 'dependencies', 'flow', 'flowchart', 'tree', '拓扑', '拓扑图', '架构', '架构图', '部署', '部署图', '依赖'].includes(t) || t.includes('topo');
}

// statusOf 状态词归一：ok|warn|down|undefined（未识别词不臆断，前端按未知态渲染）。
function statusOf(v: unknown): ChartNodeStatus | undefined {
  const s = txt(v).trim().toLowerCase();
  if (['ok', 'healthy', 'health', 'normal', 'up', 'running', 'online', 'active', 'green', 'pass', 'good', '正常', '健康', '在线'].includes(s)) return 'ok';
  if (['warn', 'warning', 'degraded', 'pending', 'yellow', 'slow', 'busy', '警告', '降级', '缓慢'].includes(s)) return 'warn';
  if (['down', 'error', 'critical', 'crit', 'failed', 'fail', 'crash', 'crashed', 'offline', 'dead', 'red', 'unreachable', 'stopped', '宕机', '故障', '异常', '失败', '停止', '离线'].includes(s)) return 'down';
  return undefined;
}

function normalizePie(o: Record<string, unknown>): ChartSpecVM | null {
  const items: ChartItemVM[] = [];
  for (const it of Array.isArray(o.items) ? o.items : []) {
    const m = asObject(it);
    if (!m) continue;
    const v = num(field(m, ['value', 'percent', 'v']));
    if (v === null || v <= 0) continue; // 负值/零占比是脏数据，不入图
    items.push({ label: txt(field(m, ['label', 'name'])), value: v });
  }
  if (items.length === 0) return null;
  items.sort((a, b) => b.value - a.value); // 大片从 12 点顺时针，图例同序
  return { kind: 'pie', title: txt(o.title), unit: txt(o.unit) || undefined, items };
}

// normalizeBar 与 line 同构解析（series/points 容错），差异：单点即成柱（类目无需两点）。
function normalizeBar(o: Record<string, unknown>): ChartSpecVM | null {
  const series: ChartSeriesVM[] = [];
  for (const sr of Array.isArray(o.series) ? o.series : []) {
    const m = asObject(sr);
    if (!m) continue;
    const points: ChartPointVM[] = [];
    for (const p of Array.isArray(m.points) ? m.points : []) {
      const pm = asObject(p);
      if (!pm) continue;
      const v = num(field(pm, ['v', 'value']));
      if (v === null || v < 0) continue;
      points.push({ t: txt(field(pm, ['t', 'time', 'label'])), v });
    }
    if (points.length >= 1) series.push({ label: txt(field(m, ['label', 'name'])), points });
  }
  if (series.length === 0) return null;
  return { kind: 'bar', title: txt(o.title), unit: txt(o.unit) || undefined, series };
}

function normalizeLine(o: Record<string, unknown>): ChartSpecVM | null {
  const series: ChartSeriesVM[] = [];
  for (const sr of Array.isArray(o.series) ? o.series : []) {
    const m = asObject(sr);
    if (!m) continue;
    const points: ChartPointVM[] = [];
    for (const p of Array.isArray(m.points) ? m.points : []) {
      const pm = asObject(p);
      if (!pm) continue;
      const v = num(field(pm, ['v', 'value']));
      if (v === null || v < 0) continue;
      points.push({ t: txt(field(pm, ['t', 'time', 'label'])), v });
    }
    if (points.length >= 2) series.push({ label: txt(field(m, ['label', 'name'])), points });
  }
  if (series.length === 0) return null;
  return { kind: 'line', title: txt(o.title), unit: txt(o.unit) || undefined, series };
}

// normalizeTopo 拓扑图：id/label 互回退、状态词归一、按 id 与 label 双索引解析边端点——
// 两端都解析不到的边剔除（协议层忠实保留，渲染层宁缺毋滥）。节点/边设上限防刷屏。
const TOPO_NODE_CAP = 32;
const TOPO_EDGE_CAP = 64;

function normalizeTopo(o: Record<string, unknown>): ChartSpecVM | null {
  const nodes: ChartNodeVM[] = [];
  const byId = new Map<string, number>();
  const byLabel = new Map<string, number>();
  for (const it of Array.isArray(o.nodes) ? o.nodes : []) {
    const m = asObject(it);
    if (!m || nodes.length >= TOPO_NODE_CAP) continue;
    let id = txt(field(m, ['id', 'key', 'name']));
    let label = txt(field(m, ['label', 'name', 'title', 'id']));
    if (!id && !label) continue;
    if (!id) id = label;
    if (!label) label = id;
    if (byId.has(id)) continue; // 重复 id：首个胜出，重复边统一挂首节点
    byId.set(id, nodes.length);
    byLabel.set(label, nodes.length);
    nodes.push({ id, label, status: statusOf(field(m, ['status', 'state', 'health'])), group: txt(field(m, ['group', 'layer', 'zone', 'tier', 'cluster'])) || undefined });
  }
  if (nodes.length === 0) return null;
  const edges: import('../types/domain').ChartEdgeVM[] = [];
  for (const it of Array.isArray(o.edges) ? o.edges : []) {
    const m = asObject(it);
    if (!m || edges.length >= TOPO_EDGE_CAP) continue;
    const fromKey = txt(field(m, ['from', 'source', 'src']));
    const toKey = txt(field(m, ['to', 'target', 'dst', 'dest']));
    if (!fromKey || !toKey) continue;
    const from = byId.get(fromKey) ?? byLabel.get(fromKey);
    const to = byId.get(toKey) ?? byLabel.get(toKey);
    if (from === undefined || to === undefined) continue;
    edges.push({ from: nodes[from].id, to: nodes[to].id, label: txt(field(m, ['label', 'name'])) || undefined, status: statusOf(field(m, ['status', 'state', 'health'])) });
  }
  return { kind: 'topo', title: txt(o.title), nodes, edges };
}

// normalizeTimeline 时间线：label/desc 互回退（全缺丢弃）、time/status 键回退
// （状态词同 statusOf 归一），与 Go 侧 chartEvents 同语义；上限同 Go 40 条。
const TIMELINE_EVENT_CAP = 40;

function normalizeTimeline(o: Record<string, unknown>): ChartSpecVM | null {
  const events: ChartEventVM[] = [];
  for (const it of Array.isArray(o.events) ? o.events : []) {
    const m = asObject(it);
    if (!m || events.length >= TIMELINE_EVENT_CAP) continue;
    let label = txt(field(m, ['label', 'name', 'title', 'event']));
    let desc = txt(field(m, ['desc', 'description', 'detail', 'note', 'message']));
    if (!label) {
      label = desc;
      desc = '';
    }
    if (!label) continue;
    events.push({
      time: txt(field(m, ['time', 't', 'at', 'when', 'timestamp'])) || undefined,
      label,
      status: statusOf(field(m, ['status', 'state', 'health'])),
      desc: desc || undefined,
    });
  }
  if (events.length === 0) return null;
  return { kind: 'timeline', title: txt(o.title), events };
}

// normalizeCharts 解析报告 charts 字段：非数组形态兜底（对象包数组、其余丢弃），
// 逐项归一剔除无有效数据的 spec。任何输入都不会抛错。
export function normalizeCharts(raw: unknown): ChartSpecVM[] {
  let arr: unknown[] = [];
  if (Array.isArray(raw)) arr = raw;
  else if (asObject(raw)) arr = [raw];
  const out: ChartSpecVM[] = [];
  for (const item of arr) {
    const o = asObject(item);
    if (!o) continue;
    const kind = pickKind(o);
    if (kind === 'pie') {
      const spec = normalizePie(o);
      if (spec) out.push(spec);
    } else if (kind === 'line') {
      const spec = normalizeLine(o);
      if (spec) out.push(spec);
    } else if (kind === 'bar') {
      const spec = normalizeBar(o);
      if (spec) out.push(spec);
    } else if (kind === 'topo') {
      const spec = normalizeTopo(o);
      if (spec) out.push(spec);
    } else if (kind === 'timeline') {
      const spec = normalizeTimeline(o);
      if (spec) out.push(spec);
    }
  }
  return out;
}

// fmtNum 坐标轴/图例数值格式：0 与整数值整写（计数型刻度 "2.0" 观感差，批次一百五十二
// 收编）；其余 ≥100 取整，≥1 一位小数，否则两位。
export function fmtNum(v: number): string {
  if (v === 0 || Number.isInteger(v)) return String(v);
  const abs = Math.abs(v);
  if (abs >= 100) return v.toFixed(0);
  if (abs >= 1) return v.toFixed(1);
  return v.toFixed(2);
}

// niceIntTicks 计数型（全整数）值域的整数刻度族：1-2-5 步进向上取整，含 0 基线，
// 末条覆盖 maxV*1.08——返回 top 供调用方作值域上限，让数据最大值落在网格线附近而非
// 悬在刻度带中段（治「会话数 0/0.27/0.54」这类比例刻度刷小数，批次一百五十二）。
export function niceIntTicks(maxV: number): { ticks: number[]; top: number } {
  const raw = Math.max(maxV, 1) / 4;
  const mag = 10 ** Math.floor(Math.log10(raw));
  let step = mag * 10;
  for (const m of [1, 2, 5]) {
    if (mag * m >= raw) {
      step = mag * m;
      break;
    }
  }
  step = Math.max(1, step);
  const top = Math.ceil((maxV * 1.08) / step) * step;
  const ticks: number[] = [];
  for (let v = 0; v <= top + step / 2; v += step) ticks.push(v);
  return { ticks, top };
}
