// 总览纯工具：趋势折线 spec 构造与成本格式化（无状态、无渲染依赖）。
import type { ChartSpecVM } from '../../types/domain';

export function lineSpec(title: string, points: { date: string; v: number }[], unit?: string): Extract<ChartSpecVM, { kind: 'line' }> {
  return {
    kind: 'line',
    title,
    unit,
    series: [{ label: title, points: points.map((p) => ({ t: p.date, v: p.v })) }],
  };
}

export function fmtCost(n: number): string {
  return `$${n.toFixed(n > 0 && n < 0.01 ? 4 : 2)}`;
}
