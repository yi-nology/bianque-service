// 饼图（donut 形态）：纯 SVG 扇区 + HTML 图例；扇区 hover 高亮 + 原生 <title> 提示。
// 只消费 utils/charts.ts 归一后的 ChartSpecVM（value>0、降序），组件内不做数据容错。
import { useState } from 'react';
import { Typography } from 'antd';
import type { ChartSpecVM } from '../../types/domain';
import { chartColor, fmtNum } from '../../utils/charts';

type PieSpec = Extract<ChartSpecVM, { kind: 'pie' }>;

// 扇区环带 path：外弧 a0→a1（弧度，-PI/2 为 12 点方向）+ 内弧回连。
function arcPath(cx: number, cy: number, rOuter: number, rInner: number, a0: number, a1: number): string {
  const large = a1 - a0 > Math.PI ? 1 : 0;
  const x = (r: number, a: number) => cx + r * Math.cos(a);
  const y = (r: number, a: number) => cy + r * Math.sin(a);
  return [
    `M ${x(rOuter, a0)} ${y(rOuter, a0)}`,
    `A ${rOuter} ${rOuter} 0 ${large} 1 ${x(rOuter, a1)} ${y(rOuter, a1)}`,
    `L ${x(rInner, a1)} ${y(rInner, a1)}`,
    `A ${rInner} ${rInner} 0 ${large} 0 ${x(rInner, a0)} ${y(rInner, a0)}`,
    'Z',
  ].join(' ');
}

export function PieChart({ spec }: { spec: PieSpec }) {
  const [hover, setHover] = useState<number | null>(null);
  const total = spec.items.reduce((s, it) => s + it.value, 0);

  // 单扇区时留极小缺口，避免 2π 弧的退化 path。
  let acc = -Math.PI / 2;
  const sectors = spec.items.map((it, i) => {
    const a0 = acc;
    acc += (it.value / total) * Math.PI * 2;
    const a1 = spec.items.length === 1 && i === 0 ? a0 + Math.PI * 2 - 1e-4 : acc;
    return { item: it, i, a0, a1, pct: (it.value / total) * 100 };
  });

  return (
    <div style={{ display: 'flex', gap: 14, alignItems: 'center' }}>
      <svg viewBox="0 0 120 120" width={104} height={104} style={{ flexShrink: 0 }}>
        {sectors.map(({ item, i, a0, a1, pct }) => (
          <path
            key={i}
            d={arcPath(60, 60, 56, 34, a0, a1)}
            fill={chartColor(i)}
            strokeWidth={1}
            opacity={hover === null || hover === i ? 1 : 0.35}
            onMouseEnter={() => setHover(i)}
            onMouseLeave={() => setHover(null)}
            style={{ stroke: 'var(--chart-bg)', transition: 'opacity .15s' }}
          >
            <title>{`${item.label || `项 ${i + 1}`}：${fmtNum(item.value)}${spec.unit ?? ''}（${pct.toFixed(1)}%）`}</title>
          </path>
        ))}
      </svg>
      <div style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 3 }}>
        {sectors.map(({ item, i, pct }) => (
          <div
            key={i}
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              fontSize: 12,
              opacity: hover === null || hover === i ? 1 : 0.55,
            }}
            onMouseEnter={() => setHover(i)}
            onMouseLeave={() => setHover(null)}
          >
            <span style={{ width: 8, height: 8, borderRadius: 2, background: chartColor(i), flexShrink: 0 }} />
            <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', flex: 1 }}>
              {item.label || `项 ${i + 1}`}
            </span>
            <Typography.Text type="secondary" className="mono" style={{ fontSize: 11, flexShrink: 0 }}>
              {fmtNum(item.value)}
              {spec.unit ?? ''} · {pct.toFixed(0)}%
            </Typography.Text>
          </div>
        ))}
      </div>
    </div>
  );
}
