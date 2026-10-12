// 迷你趋势线（KPI 卡内嵌，批次一百六十六）：无轴无刻度无交互的单行 sparkline——
// 总览卡数字下方垫一条形态线，趋势一眼可读（对标 Grafana/Langfuse KPI 卡形态）。
// 数据点 <2 时渲染占位平线（与零值序列同形态，不闪空）。坐标基于 viewBox 计算，
// svg 以 width:100% 缩放；末点高亮圆点指最新值。
import { useId } from 'react';

const W = 120;
const H = 30;
const PAD_Y = 3;

export function Sparkline({ points: pointsArg, color = 'var(--fn-color-brand)' }: { points: number[]; color?: string }) {
  // 空序列（接口未返回/窗口空）按两点平线渲染，占位不闪空。
  const points = pointsArg.length > 0 ? pointsArg : [0, 0];
  const gradientId = `bq-spark${useId().replace(/:/g, '')}`;
  // 归一化：全等值（含全零/单点）时线走垂直中位——形态线不撒谎也不放大噪声。
  const min = Math.min(...points);
  const max = Math.max(...points);
  const span = max - min;
  const xOf = (i: number) => (points.length > 1 ? (i / (points.length - 1)) * W : W / 2);
  const yOf = (v: number) => (span === 0 ? H / 2 : PAD_Y + (H - PAD_Y * 2) * (1 - (v - min) / span));
  const d = points.map((v, i) => `${i === 0 ? 'M' : 'L'} ${xOf(i).toFixed(1)} ${yOf(v).toFixed(1)}`).join(' ');
  const lastX = xOf(points.length - 1);
  const lastY = yOf(points[points.length - 1] ?? min);

  return (
    <svg className="bq-spark" viewBox={`0 0 ${W} ${H}`} width="100%" height={H} preserveAspectRatio="none" aria-hidden>
      <defs>
        <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" style={{ stopColor: color, stopOpacity: 0.25 }} />
          <stop offset="100%" style={{ stopColor: color, stopOpacity: 0.02 }} />
        </linearGradient>
      </defs>
      {points.length > 1 && (
        <path
          d={`${d} L ${W} ${H} L 0 ${H} Z`}
          fill={`url(#${gradientId})`}
          stroke="none"
        />
      )}
      <path className="bq-spark-line" d={d} fill="none" stroke={color} strokeWidth={1.6} strokeLinejoin="round" strokeLinecap="round" />
      <circle cx={lastX} cy={lastY} r={2.4} fill={color} />
    </svg>
  );
}
