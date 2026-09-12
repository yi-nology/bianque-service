// 折线图（多系列时序）：纯 SVG——y 轴网格与刻度、x 标签抽稀、数据点、
// hover 最近采样点竖线 + 提示框。坐标基于 viewBox 计算，svg 以 width:100% 缩放。
import { useMemo, useState } from 'react';
import { Typography } from 'antd';
import type { ChartSpecVM } from '../../types/domain';
import { chartColor, fmtNum } from '../../utils/charts';

type LineSpec = Extract<ChartSpecVM, { kind: 'line' }>;

const W = 560;
const H = 210;
const PAD = { l: 46, r: 14, t: 12, b: 26 };
const INNER_W = W - PAD.l - PAD.r;
const INNER_H = H - PAD.t - PAD.b;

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

  // x 标签取最长系列的 t（全空则退化为序号），最多 6 个避免拥挤。
  const labelSrc = spec.series.reduce((a, b) => (b.points.length > a.points.length ? b : a), spec.series[0]);
  const labelStep = Math.max(1, Math.ceil(maxLen / 6));

  const onMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const vx = ((e.clientX - rect.left) / rect.width) * W;
    if (vx < PAD.l - 6 || vx > W - PAD.r + 6) {
      setHoverIdx(null);
      return;
    }
    // hover 列对齐最长系列（各系列 tooltip 值按同比例索引取就近点）。
    const stepX = maxLen > 1 ? INNER_W / (maxLen - 1) : INNER_W / 2;
    const idx = Math.round((vx - PAD.l) / stepX);
    setHoverIdx(Math.max(0, Math.min(maxLen - 1, idx)));
  };

  // hover 列：各系列该比例位置的就近点（点数不一致时按索引比例折算）。
  const hoverInfo =
    hoverIdx === null
      ? null
      : spec.series.map((s, si) => {
          const pi = Math.min(s.points.length - 1, Math.round((hoverIdx / Math.max(1, maxLen - 1)) * (s.points.length - 1)));
          return { label: s.label || `系列 ${si + 1}`, point: s.points[pi], color: chartColor(si) };
        });
  const hoverTip = labelSrc.points[hoverIdx ?? 0]?.t || `#${(hoverIdx ?? 0) + 1}`;

  return (
    <div style={{ position: 'relative' }}>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" onMouseMove={onMove} onMouseLeave={() => setHoverIdx(null)}>
        {/* y 网格 + 刻度 */}
        {ticks.map((tv, i) => {
          const y = PAD.t + INNER_H * (1 - tv / yMax);
          return (
            <g key={i}>
              <line x1={PAD.l} x2={W - PAD.r} y1={y} y2={y} style={{ stroke: 'var(--grid-line)' }} strokeWidth={1} />
              <text x={PAD.l - 6} y={y + 3} textAnchor="end" fontSize={10} style={{ fill: 'var(--text-secondary)' }} className="mono">
                {fmtNum(tv)}
              </text>
            </g>
          );
        })}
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
        {hoverIdx !== null &&
          (() => {
            const stepX = maxLen > 1 ? INNER_W / (maxLen - 1) : INNER_W / 2;
            const x = PAD.l + hoverIdx * stepX;
            return <line x1={x} x2={x} y1={PAD.t} y2={PAD.t + INNER_H} style={{ stroke: 'var(--grid-line-strong)' }} strokeDasharray="3 3" />;
          })()}
        {/* 系列折线 + 数据点 */}
        {spec.series.map((s, si) => {
          const pts = s.points.map((_, pi) => xy(si, pi));
          const d = pts.map(([x, y], i) => `${i === 0 ? 'M' : 'L'} ${x.toFixed(1)} ${y.toFixed(1)}`).join(' ');
          const sLabel = s.label || `系列 ${si + 1}`;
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
      {/* 图例 */}
      <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', marginTop: -4 }}>
        {spec.series.map((s, si) => (
          <span key={si} style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 11, color: 'var(--text-secondary)' }}>
            <span style={{ width: 8, height: 8, borderRadius: '50%', background: chartColor(si) }} />
            {s.label || `系列 ${si + 1}`}
          </span>
        ))}
      </div>
      {/* hover 提示框（跟随列位置，靠边翻转） */}
      {hoverInfo && (
        <div
          style={{
            position: 'absolute',
            top: 2,
            left: `${Math.min(82, Math.max(18, ((PAD.l + (hoverIdx ?? 0) * (maxLen > 1 ? INNER_W / (maxLen - 1) : INNER_W / 2)) / W) * 100))}%`,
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
            {hoverTip}
          </Typography.Text>
          {hoverInfo.map(({ label, point, color }, i) => (
            <div key={i} style={{ fontSize: 11, display: 'flex', alignItems: 'center', gap: 5 }}>
              <span style={{ width: 7, height: 7, borderRadius: '50%', background: color }} />
              <span>{label}</span>
              <span className="mono" style={{ color: 'var(--text-strong)' }}>
                {fmtNum(point.v)}
                {spec.unit ?? ''}
              </span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
