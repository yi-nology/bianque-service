// 柱状图（类目对比）：纯 SVG——y 轴网格与刻度（基线 0）、x 类目标签抽稀、
// 分组柱（多系列并排，单系列即普通柱）、hover 类目高亮 + 提示框。
// 坐标基于 viewBox 计算，svg 以 width:100% 缩放；与 LineChart 同一交互范式。
import { useMemo, useState } from 'react';
import { Typography } from 'antd';
import type { ChartSpecVM } from '../../types/domain';
import { chartColor, fmtNum } from '../../utils/charts';

type BarSpec = Extract<ChartSpecVM, { kind: 'bar' }>;

const W = 560;
const H = 210;
const PAD = { l: 46, r: 14, t: 12, b: 26 };
const INNER_W = W - PAD.l - PAD.r;
const INNER_H = H - PAD.t - PAD.b;

export function BarChart({ spec }: { spec: BarSpec }) {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  // 类目轴取最长系列的 t；y 值域含 0 基线（容忍负值时基线落在数据最小值）。
  const { cats, yMin, yTop, ticks, maxLen } = useMemo(() => {
    let len = 0;
    let dMin = 0;
    let dMax = 0;
    for (const s of spec.series) {
      len = Math.max(len, s.points.length);
      for (const p of s.points) {
        dMin = Math.min(dMin, p.v);
        dMax = Math.max(dMax, p.v);
      }
    }
    const top = dMax <= 0 ? 1 : dMax * 1.08;
    const lo = dMin >= 0 ? 0 : dMin * 1.08;
    const ticksLocal = dMax <= 0 && lo === 0 ? [0, 1] : [0, 0.25, 0.5, 0.75, 1].map((r) => lo + (top - lo) * r);
    return { cats: len, yMin: lo, yTop: top, ticks: ticksLocal, maxLen: len };
  }, [spec]);

  const yOf = (v: number) => PAD.t + INNER_H * (1 - (v - yMin) / (yTop - yMin));
  const groupW = cats > 0 ? INNER_W / cats : INNER_W;
  const barW = Math.max(2, (groupW * 0.62) / Math.max(1, spec.series.length));

  // x 标签抽稀（最多 6 个），类目名取最长系列的 t。
  const labelSrc = spec.series.reduce((a, b) => (b.points.length > a.points.length ? b : a), spec.series[0]);
  const labelStep = Math.max(1, Math.ceil(maxLen / 6));
  const xOf = (ci: number) => PAD.l + groupW * (ci + 0.5);

  const onMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const vx = ((e.clientX - rect.left) / rect.width) * W;
    if (vx < PAD.l - 6 || vx > W - PAD.r + 6) {
      setHoverIdx(null);
      return;
    }
    setHoverIdx(Math.max(0, Math.min(cats - 1, Math.floor((vx - PAD.l) / groupW))));
  };

  const zeroY = yOf(0);
  const hoverTip = hoverIdx !== null ? labelSrc.points[hoverIdx]?.t || `#${hoverIdx + 1}` : '';

  return (
    <div style={{ position: 'relative' }}>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" onMouseMove={onMove} onMouseLeave={() => setHoverIdx(null)}>
        {/* y 网格 + 刻度 */}
        {ticks.map((tv, i) => {
          const y = yOf(tv);
          return (
            <g key={i}>
              <line x1={PAD.l} x2={W - PAD.r} y1={y} y2={y} style={{ stroke: 'var(--grid-line)' }} strokeWidth={1} />
              <text x={PAD.l - 6} y={y + 3} textAnchor="end" fontSize={10} style={{ fill: 'var(--text-secondary)' }} className="mono">
                {fmtNum(tv)}
              </text>
            </g>
          );
        })}
        {/* hover 类目高亮带 */}
        {hoverIdx !== null && (
          <rect
            x={PAD.l + hoverIdx * groupW}
            y={PAD.t}
            width={groupW}
            height={INNER_H}
            style={{ fill: 'var(--grid-line)' }}
            opacity={0.25}
          />
        )}
        {/* 分组柱：每类目内各系列并排 */}
        {spec.series.map((s, si) =>
          s.points.map((p, pi) => {
            const x = PAD.l + groupW * pi + (groupW - barW * spec.series.length) / 2 + si * barW;
            const y = yOf(p.v);
            return (
              <rect
                key={`${si}-${pi}`}
                x={x}
                y={Math.min(y, zeroY)}
                width={barW - 1.5}
                height={Math.max(1, Math.abs(zeroY - y))}
                fill={chartColor(si)}
                opacity={hoverIdx === null || hoverIdx === pi ? 1 : 0.45}
              >
                <title>{`${s.label || `系列 ${si + 1}`} · ${p.t || pi + 1}：${fmtNum(p.v)}${spec.unit ?? ''}`}</title>
              </rect>
            );
          }),
        )}
        {/* x 类目标签（抽稀；无末位特例——类目均匀分布，强制末位会与上一显示位挤叠） */}
        {labelSrc.points.map((p, i) =>
          i % labelStep === 0 ? (
            <text key={i} x={xOf(i)} y={H - 8} textAnchor="middle" fontSize={10} style={{ fill: 'var(--text-secondary)' }}>
              {p.t || i + 1}
            </text>
          ) : null,
        )}
      </svg>
      {/* 图例（多系列才有区分意义） */}
      {spec.series.length > 1 && (
        <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', marginTop: -4 }}>
          {spec.series.map((s, si) => (
            <span key={si} style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 11, color: 'var(--text-secondary)' }}>
              <span style={{ width: 8, height: 8, borderRadius: '50%', background: chartColor(si) }} />
              {s.label || `系列 ${si + 1}`}
            </span>
          ))}
        </div>
      )}
      {/* hover 提示框 */}
      {hoverIdx !== null && (
        <div
          style={{
            position: 'absolute',
            top: 2,
            left: `${Math.min(82, Math.max(18, (xOf(hoverIdx) / W) * 100))}%`,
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
          {spec.series.map((s, si) => (
            <div key={si} style={{ fontSize: 11, display: 'flex', alignItems: 'center', gap: 5 }}>
              <span style={{ width: 7, height: 7, borderRadius: '50%', background: chartColor(si) }} />
              <span>{s.label || `系列 ${si + 1}`}</span>
              <span className="mono" style={{ color: 'var(--text-strong)' }}>
                {fmtNum(s.points[hoverIdx]?.v ?? 0)}
                {spec.unit ?? ''}
              </span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
