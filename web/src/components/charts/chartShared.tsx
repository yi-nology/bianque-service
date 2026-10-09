// 折线/柱状图共享脚手架（曾逐字节复制两份：viewBox 常量、y 网格、图例、hover 提示框、
// x 标签抽稀）。饼图是扇区-图例联动形态，不在此列。坐标基于 viewBox 计算，
// svg 以 width:100% 缩放——两个图表共用同一交互范式。
import type React from 'react';
import { Typography } from 'antd';
import { chartColor, fmtNum } from '../../utils/charts';
import type { ChartNodeStatus } from '../../types/domain';

// 状态色与文案（拓扑/时间线共用单源；与 charts.ts 调色板同族绿/黄/橙，
// 未知态用次级文本色不臆断）。
export const STATUS_COLOR: Record<ChartNodeStatus, string> = { ok: '#3fb950', warn: '#fadb14', down: '#ff7a45' };
export const STATUS_TEXT: Record<ChartNodeStatus, string> = { ok: '正常', warn: '警告', down: '异常' };
export const statusColor = (s: ChartNodeStatus | undefined): string => (s ? STATUS_COLOR[s] : 'var(--text-secondary)');

export const CHART_W = 560;
export const CHART_H = 210;
export const CHART_PAD = { l: 46, r: 14, t: 12, b: 26 };
export const CHART_INNER_W = CHART_W - CHART_PAD.l - CHART_PAD.r;
export const CHART_INNER_H = CHART_H - CHART_PAD.t - CHART_PAD.b;

// seriesName 系列展示名（label 缺省回落序号）。
export const seriesName = (label: string | undefined, si: number): string => label || `系列 ${si + 1}`;

// labelSrcOf x 标签取最长系列的 t（全空则渲染层退化为序号）。
export function labelSrcOf<T extends { points: { t: string }[] }>(series: T[]): T {
  return series.reduce((a, b) => (b.points.length > a.points.length ? b : a), series[0]);
}

// labelStepOf x 标签抽稀步长（最多 6 个避免拥挤）。
export const labelStepOf = (maxLen: number): number => Math.max(1, Math.ceil(maxLen / 6));

// vxOf 鼠标事件 → viewBox x 坐标（getBoundingClientRect 反推缩放比）。
export function vxOf(e: React.MouseEvent<SVGSVGElement>): number {
  const rect = e.currentTarget.getBoundingClientRect();
  return ((e.clientX - rect.left) / rect.width) * CHART_W;
}

// YGrid y 轴网格线 + 刻度值（yOf 把刻度值换算成 viewBox y，两图值域语义不同各自闭包）。
export function YGrid({ ticks, yOf }: { ticks: number[]; yOf: (v: number) => number }) {
  return (
    <>
      {ticks.map((tv, i) => {
        const y = yOf(tv);
        return (
          <g key={i}>
            <line x1={CHART_PAD.l} x2={CHART_W - CHART_PAD.r} y1={y} y2={y} style={{ stroke: 'var(--grid-line)' }} strokeWidth={1} />
            <text x={CHART_PAD.l - 6} y={y + 3} textAnchor="end" fontSize={10} style={{ fill: 'var(--text-secondary)' }} className="mono">
              {fmtNum(tv)}
            </text>
          </g>
        );
      })}
    </>
  );
}

// ChartLegend 多系列图例（颜色按系列序号取调色板；单系列是否有图例由调用方定）。
// 传 onToggle 即进入点击显隐形态：点图例切换对应系列的可见性（hidden 集合受控于调用方），
// 隐藏项 40% 透明——多系列对比里临时摘掉噪声系列的轻交互。
export function ChartLegend({ labels, hidden, onToggle }: {
  labels: string[];
  hidden?: Set<number>;
  onToggle?: (i: number) => void;
}) {
  const interactive = typeof onToggle === 'function';
  return (
    <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', marginTop: -4 }}>
      {labels.map((lb, si) => {
        const off = hidden?.has(si) ?? false;
        return (
          <span
            key={si}
            title={interactive ? '点击显示/隐藏该系列' : undefined}
            onClick={interactive ? () => onToggle(si) : undefined}
            style={{
              display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 11, color: 'var(--text-secondary)',
              cursor: interactive ? 'pointer' : undefined, opacity: off ? 0.4 : 1, userSelect: interactive ? 'none' : undefined,
            }}
          >
            <span style={{ width: 8, height: 8, borderRadius: '50%', background: chartColor(si) }} />
            {lb}
          </span>
        );
      })}
    </div>
  );
}

// ChartTip hover 提示框（跟随列位置百分比，靠边 18%~82% 翻转）。
export function ChartTip({ xPercent, title, rows }: {
  xPercent: number;
  title: string;
  rows: { label: string; value: string; color: string }[];
}) {
  return (
    <div
      style={{
        position: 'absolute',
        top: 2,
        left: `${Math.min(82, Math.max(18, xPercent))}%`,
        transform: 'translateX(-50%)',
        background: 'var(--bg-chart-tip)',
        border: '1px solid var(--border)',
        borderRadius: 6,
        padding: '4px 8px',
        pointerEvents: 'none',
        whiteSpace: 'nowrap',
        zIndex: 2,
      }}
    >
      <Typography.Text type="secondary" style={{ fontSize: 10, display: 'block' }}>
        {title}
      </Typography.Text>
      {rows.map(({ label, value, color }, i) => (
        <div key={i} style={{ fontSize: 11, display: 'flex', alignItems: 'center', gap: 5 }}>
          <span style={{ width: 7, height: 7, borderRadius: '50%', background: color }} />
          <span>{label}</span>
          <span className="mono" style={{ color: 'var(--text-strong)' }}>
            {value}
          </span>
        </div>
      ))}
    </div>
  );
}
