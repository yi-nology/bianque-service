// 折线图（多系列时序）：纯 SVG——y 轴网格与刻度、x 标签抽稀、数据点、
// hover 最近采样点竖线 + 提示框。脚手架单源 chartShared；坐标基于 viewBox 计算。
// 展示层升级批次：图例点击显隐系列、单系列面积渐变填充、入场描画动画
// （pathLength=1 + styles.css bq-line-draw，尊重 prefers-reduced-motion）、
// 密集采样（单系列 >40 点）收敛为纯曲线去数据点刷屏。
import { useId, useMemo, useState } from 'react';
import type { ChartSpecVM } from '../../types/domain';
import { chartColor, fmtNum, niceIntTicks } from '../../utils/charts';
import {
  CHART_H as H, CHART_INNER_H as INNER_H, CHART_INNER_W as INNER_W, CHART_PAD as PAD, CHART_W as W,
  ChartLegend, ChartTip, YGrid, labelSrcOf, labelStepOf, seriesName, vxOf,
} from './chartShared';

type LineSpec = Extract<ChartSpecVM, { kind: 'line' }>;

const DOTS_MAX_POINTS = 40; // 单系列点数超过此值隐藏数据点（密集曲线点标签互相覆盖）

export function LineChart({ spec }: { spec: LineSpec }) {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const [hidden, setHidden] = useState<Set<number>>(new Set());

  const visible = spec.series.map((s, i) => ({ s, si: i })).filter(({ si }) => !hidden.has(si));

  const { yMax, ticks, maxLen } = useMemo(() => {
    let maxV = 0;
    let len = 0;
    let allInt = true;
    for (const s of spec.series) len = Math.max(len, s.points.length);
    for (const { s } of visible)
      for (const p of s.points) {
        maxV = Math.max(maxV, p.v);
        if (!Number.isInteger(p.v)) allInt = false;
      }
    // 全零序列（计数类指标常态）用 0/1 两条整数网格线；计数型（全整数）用 1-2-5 步进
    // 整数刻度——比例刻度会把「1 个会话」铺成 0.27/0.54 小数轴（批次一百五十二）。
    if (maxV <= 0) return { yMax: 1, ticks: [0, 1], maxLen: len };
    if (allInt) {
      const n = niceIntTicks(maxV);
      return { yMax: n.top, ticks: n.ticks, maxLen: len };
    }
    const yTop = maxV * 1.08;
    return { yMax: yTop, ticks: [0, 0.25, 0.5, 0.75, 1].map((r) => r * yTop), maxLen: len };
  }, [spec, visible]);

  // xy 各系列自身点数均分（系列间点数可能不同）；直接吃系列对象，显隐不影响坐标语义。
  const xyOf = (s: LineSpec['series'][number], pi: number): [number, number] => {
    const stepX = s.points.length > 1 ? INNER_W / (s.points.length - 1) : INNER_W / 2;
    return [PAD.l + pi * stepX, PAD.t + INNER_H * (1 - s.points[pi].v / yMax)];
  };

  const labelSrc = labelSrcOf(spec.series);
  const labelStep = labelStepOf(maxLen);
  const hoverStepX = maxLen > 1 ? INNER_W / (maxLen - 1) : INNER_W / 2;
  const showDots = maxLen <= DOTS_MAX_POINTS;
  // 渐变 id：useId 页面内唯一（同报告多图并存），剥掉冒号保 url(#) 引用安全。
  const gradientId = `bq-area${useId().replace(/:/g, '')}`;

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
      : visible.map(({ s, si }) => {
          const pi = Math.min(s.points.length - 1, Math.round((hoverIdx / Math.max(1, maxLen - 1)) * (s.points.length - 1)));
          return { label: seriesName(s.label, si), point: s.points[pi], color: chartColor(si) };
        });
  const hoverTip = labelSrc.points[hoverIdx ?? 0]?.t || `#${(hoverIdx ?? 0) + 1}`;

  const toggle = (i: number) =>
    setHidden((h) => {
      const next = new Set(h);
      if (next.has(i)) next.delete(i);
      else next.add(i);
      return next;
    });

  // 单可见系列才有面积渐变（多系列叠加会互相糊）；渐变 id 须页面内唯一（同报告多图并存）。
  const solo = visible.length === 1 ? visible[0] : null;

  return (
    <div style={{ position: 'relative' }}>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" onMouseMove={onMove} onMouseLeave={() => setHoverIdx(null)}>
        {solo && (
          <defs>
            <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" style={{ stopColor: chartColor(solo.si), stopOpacity: 0.28 }} />
              <stop offset="100%" style={{ stopColor: chartColor(solo.si), stopOpacity: 0.02 }} />
            </linearGradient>
          </defs>
        )}
        {/* y 网格 + 刻度 */}
        <YGrid ticks={ticks} yOf={(tv) => PAD.t + INNER_H * (1 - tv / yMax)} />
        {/* x 标签（抽稀；标签轴取自最长系列，显隐切换不动时间轴） */}
        {labelSrc.points.map((p, i) =>
          i % labelStep === 0 || i === labelSrc.points.length - 1 ? (
            <text key={i} x={xyOf(labelSrc, i)[0]} y={H - 8} textAnchor="middle" fontSize={10} style={{ fill: 'var(--text-secondary)' }}>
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
        {/* 面积（单可见系列）：折线下方渐变垫底，延迟淡入随描画节奏 */}
        {solo && (
          <path
            className="bq-area"
            d={[
              ...solo.s.points.map((_, pi) => {
                const [x, y] = xyOf(solo.s, pi);
                return `${pi === 0 ? 'M' : 'L'} ${x.toFixed(1)} ${y.toFixed(1)}`;
              }),
              `L ${(PAD.l + (solo.s.points.length - 1) * (solo.s.points.length > 1 ? INNER_W / (solo.s.points.length - 1) : INNER_W / 2)).toFixed(1)} ${(PAD.t + INNER_H).toFixed(1)}`,
              `L ${xyOf(solo.s, 0)[0].toFixed(1)} ${(PAD.t + INNER_H).toFixed(1)}`,
              'Z',
            ].join(' ')}
            fill={`url(#${gradientId})`}
            stroke="none"
          />
        )}
        {/* 系列折线 + 数据点（描画动画：pathLength=1 + dashoffset 1→0） */}
        {visible.map(({ s, si }) => {
          const pts = s.points.map((_, pi) => xyOf(s, pi));
          const d = pts.map(([x, y], i) => `${i === 0 ? 'M' : 'L'} ${x.toFixed(1)} ${y.toFixed(1)}`).join(' ');
          const sLabel = seriesName(s.label, si);
          return (
            <g key={si}>
              <path className="bq-line" d={d} pathLength={1} fill="none" stroke={chartColor(si)} strokeWidth={1.8} strokeLinejoin="round" />
              {showDots &&
                pts.map(([x, y], pi) => (
                  <circle key={pi} className="bq-dot" cx={x} cy={y} r={2.6} fill={chartColor(si)}>
                    <title>{`${sLabel} · ${s.points[pi].t || pi + 1}：${fmtNum(s.points[pi].v)}${spec.unit ?? ''}`}</title>
                  </circle>
                ))}
            </g>
          );
        })}
      </svg>
      <ChartLegend labels={spec.series.map((s, si) => seriesName(s.label, si))} hidden={hidden} onToggle={toggle} />
      {hoverInfo && hoverInfo.length > 0 && (
        <ChartTip
          xPercent={((PAD.l + (hoverIdx ?? 0) * hoverStepX) / W) * 100}
          title={hoverTip}
          rows={hoverInfo.map(({ label, point, color }) => ({ label, value: `${fmtNum(point.v)}${spec.unit ?? ''}`, color }))}
        />
      )}
    </div>
  );
}
