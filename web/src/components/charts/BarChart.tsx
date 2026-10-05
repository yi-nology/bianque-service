// 柱状图（类目对比）：纯 SVG——y 轴网格与刻度（基线 0）、x 类目标签抽稀、
// 分组柱（多系列并排，单系列即普通柱）、hover 类目高亮 + 提示框。
// 脚手架单源 chartShared，与 LineChart 同一交互范式；坐标基于 viewBox 计算。
// 展示层升级批次：图例点击显隐系列、入场自零线生长动画（styles.css bq-bar-grow）。
import { useMemo, useState } from 'react';
import type { ChartSpecVM } from '../../types/domain';
import { chartColor, fmtNum, niceIntTicks } from '../../utils/charts';
import {
  CHART_H as H, CHART_INNER_H as INNER_H, CHART_INNER_W as INNER_W, CHART_PAD as PAD, CHART_W as W,
  ChartLegend, ChartTip, YGrid, labelSrcOf, labelStepOf, seriesName, vxOf,
} from './chartShared';

type BarSpec = Extract<ChartSpecVM, { kind: 'bar' }>;

export function BarChart({ spec }: { spec: BarSpec }) {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const [hidden, setHidden] = useState<Set<number>>(new Set());

  const visible = spec.series.map((s, i) => ({ s, si: i })).filter(({ si }) => !hidden.has(si));

  // 类目轴取最长系列的 t；y 值域含 0 基线（容忍负值时基线落在数据最小值），只算可见系列。
  const { cats, yMin, yTop, ticks, maxLen } = useMemo(() => {
    let len = 0;
    let dMin = 0;
    let dMax = 0;
    let allInt = true;
    for (const s of spec.series) len = Math.max(len, s.points.length);
    for (const { s } of visible) {
      for (const p of s.points) {
        dMin = Math.min(dMin, p.v);
        dMax = Math.max(dMax, p.v);
        if (!Number.isInteger(p.v)) allInt = false;
      }
    }
    // 计数型（全整数非负）用 1-2-5 步进整数刻度；负值/小数保持比例刻度（批次一百五十二）。
    if (dMax <= 0 && dMin >= 0) return { cats: len, yMin: 0, yTop: 1, ticks: [0, 1], maxLen: len };
    if (allInt && dMin >= 0) {
      const n = niceIntTicks(dMax);
      return { cats: len, yMin: 0, yTop: n.top, ticks: n.ticks, maxLen: len };
    }
    const top = dMax * 1.08;
    const lo = dMin >= 0 ? 0 : dMin * 1.08;
    const ticksLocal = [0, 0.25, 0.5, 0.75, 1].map((r) => lo + (top - lo) * r);
    return { cats: len, yMin: lo, yTop: top, ticks: ticksLocal, maxLen: len };
  }, [spec, visible]);

  const yOf = (v: number) => PAD.t + INNER_H * (1 - (v - yMin) / (yTop - yMin));
  const groupW = cats > 0 ? INNER_W / cats : INNER_W;
  // 柱宽上限：类目少（常态=TOP 分布只有两三类）时不允许柱吞满组宽——单类目曾横贯全图
  // （批次一百五十二；上限取 viewBox 单位，超限柱在组内居中）。
  const barW = Math.min(56, Math.max(2, (groupW * 0.62) / Math.max(1, visible.length)));

  const labelSrc = labelSrcOf(spec.series);
  const labelStep = labelStepOf(maxLen);
  const xOf = (ci: number) => PAD.l + groupW * (ci + 0.5);

  const onMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const vx = vxOf(e);
    if (vx < PAD.l - 6 || vx > W - PAD.r + 6) {
      setHoverIdx(null);
      return;
    }
    setHoverIdx(Math.max(0, Math.min(cats - 1, Math.floor((vx - PAD.l) / groupW))));
  };

  const zeroY = yOf(0);
  const hoverTip = hoverIdx !== null ? labelSrc.points[hoverIdx]?.t || `#${hoverIdx + 1}` : '';

  const toggle = (i: number) =>
    setHidden((h) => {
      const next = new Set(h);
      if (next.has(i)) next.delete(i);
      else next.add(i);
      return next;
    });

  return (
    <div style={{ position: 'relative' }}>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" onMouseMove={onMove} onMouseLeave={() => setHoverIdx(null)}>
        {/* y 网格 + 刻度 */}
        <YGrid ticks={ticks} yOf={yOf} />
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
        {/* 分组柱：每类目内各可见系列并排（组宽按可见系列数重分） */}
        {visible.map(({ s, si }, vIdx) =>
          s.points.map((p, pi) => {
            const x = PAD.l + groupW * pi + (groupW - barW * visible.length) / 2 + vIdx * barW;
            const y = yOf(p.v);
            return (
              <rect
                key={`${si}-${pi}`}
                className="bq-bar"
                x={x}
                y={Math.min(y, zeroY)}
                width={barW - 1.5}
                height={Math.max(1, Math.abs(zeroY - y))}
                fill={chartColor(si)}
                rx={1.5}
                opacity={hoverIdx === null || hoverIdx === pi ? 1 : 0.45}
              >
                <title>{`${seriesName(s.label, si)} · ${p.t || pi + 1}：${fmtNum(p.v)}${spec.unit ?? ''}`}</title>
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
      {/* 图例（多系列才有区分意义；点击显隐系列） */}
      {spec.series.length > 1 && (
        <ChartLegend labels={spec.series.map((s, si) => seriesName(s.label, si))} hidden={hidden} onToggle={toggle} />
      )}
      {hoverIdx !== null && (
        <ChartTip
          xPercent={(xOf(hoverIdx) / W) * 100}
          title={hoverTip}
          rows={visible.map(({ s, si }) => ({
            label: seriesName(s.label, si),
            value: `${fmtNum(s.points[hoverIdx]?.v ?? 0)}${spec.unit ?? ''}`,
            color: chartColor(si),
          }))}
        />
      )}
    </div>
  );
}
