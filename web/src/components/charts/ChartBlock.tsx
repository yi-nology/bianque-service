// 报告图表块容器：标题行（附单位）+ 饼图/折线图/柱状图/拓扑图分派。
// 由 PlanReportView 网格排布；spec 已经过 utils/charts.ts 归一，保证可画。
import { Typography } from 'antd';
import type { ChartSpecVM } from '../../types/domain';
import { PieChart } from './PieChart';
import { LineChart } from './LineChart';
import { BarChart } from './BarChart';
import { TopologyChart } from './TopologyChart';

export function ChartBlock({ spec }: { spec: ChartSpecVM }) {
  const fallbackTitle =
    spec.kind === 'pie' ? '占比分布' : spec.kind === 'bar' ? '分类对比' : spec.kind === 'topo' ? '部署拓扑' : '时序趋势';
  return (
    <div
      className="chart-enter"
      style={{
        border: '1px solid var(--border)',
        borderRadius: 6,
        padding: '8px 10px',
        background: 'var(--bg-panel-soft)',
        minWidth: 0,
      }}
    >
      <div style={{ display: 'flex', alignItems: 'baseline', gap: 6, marginBottom: 4 }}>
        <Typography.Text strong style={{ fontSize: 12 }}>
          {spec.title || fallbackTitle}
        </Typography.Text>
        {spec.kind !== 'topo' && spec.unit && (
          <Typography.Text type="secondary" className="mono" style={{ fontSize: 10 }}>
            {spec.unit}
          </Typography.Text>
        )}
      </div>
      {spec.kind === 'pie' ? (
        <PieChart spec={spec} />
      ) : spec.kind === 'bar' ? (
        <BarChart spec={spec} />
      ) : spec.kind === 'topo' ? (
        <TopologyChart spec={spec} />
      ) : (
        <LineChart spec={spec} />
      )}
    </div>
  );
}
