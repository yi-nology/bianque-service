// 折线图（多系列时序）：纯 SVG——y 轴网格与刻度、x 标签抽稀、数据点、
// hover 最近采样点竖线 + 提示框。脚手架单源 chartShared；坐标基于 viewBox 计算。
import { useMemo, useState } from 'react';
import type { ChartSpecVM } from '../../types/domain';
import { chartColor, fmtNum } from '../../utils/charts';
import {
  CHART_H as H, CHART_INNER_H as INNER_H, CHART_INNER_W as INNER_W, CHART_PAD as PAD, CHART_W as W,
  ChartLegend, ChartTip, YGrid, labelSrcOf, labelStepOf, seriesName, vxOf,
} from './chartShared';

type LineSpec = Extract<ChartSpecVM, { kind: 'line' }>;

export function LineChart({ spec }: { spec: LineSpec }) {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  const { yMax, ticks, maxLen, xy } = useMemo(() => {
    let maxV = 0;
    let len = 0;
    for (const s of spec.series) {
      len = Math.max(len, s.points.length);
      for (const p of s.points) maxV = Math.max(maxV, p.v);
    }
    const yTop = maxV <= 0 ? 1 : maxV * 1.08;
    // 全零序列（计数类指标常态）用 0/1 两条整数网格线，避免 0.25 这类小数刻度
    const ticksLocal = maxV <= 0 ? [0, 1] : [0, 0.25, 0.5, 0.75, 1].map((r) => r * yTop);
    // x 坐标按各系列自身点数均分（系列间点数可能不同）；公共函数换算 hover 用。
    const toXY = (si: number, pi: number): [number, number] => {
      const s = spec.series[si];
      const stepX = s.points.length > 1 ? INNER_W / (s.points.length - 1) : INNER_W / 2;
      return [PAD.l + pi * stepX, PAD.t + INNER_H * (1 - s.points[pi].v / yTop)];
    };
    return { yMax: yTop, ticks: ticksLocal, maxLen: len, xy: toXY };
  }, [spec]);

  const labelSrc = labelSrcOf(spec.series);
  const labelStep = labelStepOf(maxLen);
  const hoverStepX = maxLen > 1 ? INNER_W / (maxLen - 1) : INNER_W / 2;

  const onMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const vx = vxOf(e);
    if (vx < PAD.l - 6 || vx > W - PAD.r + 6) {
      setHoverIdx(null);
      return;
    }
    // hover 列对齐最长系列（各系列 tooltip 值按同比例索引取就近点）。
    const idx = Math.round((vx - PAD.l) / hoverStepX);
    setHoverIdx(Math.max(0, Math.min(maxLen - 1, idx)));
  };

  // hover 列：各系列该比例位置的就近点（点数不一致时按索引比例折算）。
  const hoverInfo =
    hoverIdx === null
      ? null
      : spec.series.map((s, si) => {
          const pi = Math.min(s.points.length - 1, Math.round((hoverIdx / Math.max(1, maxLen - 1)) * (s.points.length - 1)));
          return { label: seriesName(s.label, si), point: s.points[pi], color: chartColor(si) };
        });
  const hoverTip = labelSrc.points[hoverIdx ?? 0]?.t || `#${(hoverIdx ?? 0) + 1}`;

  return (
    <div style={{ position: 'relative' }}>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" onMouseMove={onMove} onMouseLeave={() => setHoverIdx(null)}>
        {/* y 网格 + 刻度 */}
        <YGrid ticks={ticks} yOf={(tv) => PAD.t + INNER_H * (1 - tv / yMax)} />
        {/* x 标签（抽稀） */}
        {labelSrc.points.map((p, i) =>
          i % labelStep === 0 || i === labelSrc.points.length - 1 ? (
            <text
              key={i}
              x={xy(labelSrc === spec.series[0] ? 0 : spec.series.indexOf(labelSrc), i)[0]}
              y={H - 8}
              textAnchor="middle"
              fontSize={10}
              style={{ fill: 'var(--text-secondary)' }}
            >
              {p.t || i + 1}
            </text>
          ) : null,
        )}
        {/* hover 竖线 */}
        {hoverIdx !== null && (
          <line
            x1={PAD.l + hoverIdx * hoverStepX}
            x2={PAD.l + hoverIdx * hoverStepX}
            y1={PAD.t}
            y2={PAD.t + INNER_H}
            style={{ stroke: 'var(--grid-line-strong)' }}
            strokeDasharray="3 3"
          />
        )}
        {/* 系列折线 + 数据点 */}
        {spec.series.map((s, si) => {
          const pts = s.points.map((_, pi) => xy(si, pi));
          const d = pts.map(([x, y], i) => `${i === 0 ? 'M' : 'L'} ${x.toFixed(1)} ${y.toFixed(1)}`).join(' ');
          const sLabel = seriesName(s.label, si);
          return (
            <g key={si}>
              <path d={d} fill="none" stroke={chartColor(si)} strokeWidth={1.8} strokeLinejoin="round" />
              {pts.map(([x, y], pi) => (
                <circle key={pi} cx={x} cy={y} r={2.6} fill={chartColor(si)}>
                  <title>{`${sLabel} · ${s.points[pi].t || pi + 1}：${fmtNum(s.points[pi].v)}${spec.unit ?? ''}`}</title>
                </circle>
              ))}
            </g>
          );
        })}
      </svg>
      <ChartLegend labels={spec.series.map((s, si) => seriesName(s.label, si))} />
      {hoverInfo && (
        <ChartTip
          xPercent={((PAD.l + (hoverIdx ?? 0) * hoverStepX) / W) * 100}
          title={hoverTip}
          rows={hoverInfo.map(({ label, point, color }) => ({ label, value: `${fmtNum(point.v)}${spec.unit ?? ''}`, color }))}
        />
      )}
    </div>
  );
}
