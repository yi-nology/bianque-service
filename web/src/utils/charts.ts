// Report.charts 归一化：Go 侧 ChartSpec 容错解码之后的二次把关（宽容留给格式）。
// 产出判别联合 ChartSpecVM——组件只画干净数据；无有效数据的 spec 剔除（宁缺毋滥）。
// type 归一/键名回退/数值容错与 internal/engine/protocol/report.go 同语义。
import type { ChartItemVM, ChartPointVM, ChartSeriesVM, ChartSpecVM } from '../types/domain';

// 深色主题图表调色板（饼图扇区/折线系列共用，按序循环）。
export const CHART_COLORS = ['#5b8ff6', '#3fb950', '#fadb14', '#ff7a45', '#9254de', '#36cfc9', '#ff85c0', '#ffa940'];

export function chartColor(i: number): string {
  return CHART_COLORS[i % CHART_COLORS.length];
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

// 类型归一：pie/donut→pie、line/trend/timeseries→line、bar/column/histogram→bar；
// 缺失或未知按数据形态推断。
function pickKind(o: Record<string, unknown>): 'pie' | 'line' | 'bar' | null {
  const t = txt(o.type).toLowerCase();
  if (t.includes('pie') || t.includes('donut')) return 'pie';
  if (t.includes('line') || t.includes('trend') || t.includes('timeseries') || t.includes('time_series')) return 'line';
  if (t.includes('bar') || t.includes('column') || t.includes('histogram')) return 'bar';
  if (Array.isArray(o.items) && o.items.length > 0) return 'pie';
  if (Array.isArray(o.series) && o.series.length > 0) return 'line';
  return null;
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
    }
  }
  return out;
}

// fmtNum 坐标轴/图例数值格式：≥100 取整，≥1 一位小数，否则两位。
export function fmtNum(v: number): string {
  const abs = Math.abs(v);
  if (abs >= 100) return v.toFixed(0);
  if (abs >= 1) return v.toFixed(1);
  return v.toFixed(2);
}
