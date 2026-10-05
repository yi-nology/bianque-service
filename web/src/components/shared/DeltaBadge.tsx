// 同环比小徽标：↑x% 绿 / ↓x% 红 / 持平；betterWhen 控制方向好坏（成本类降=好）。
// 无基线（prev=0）不渲染。原 OverviewView 私有件（批次一百五十八），提升 shared
// 供总览/画像等跨卡复用。
import { Typography } from 'antd';
import { pctDelta } from '../../utils/overview';
import { TONE } from '../../theme';

export function DeltaBadge(props: { cur: number; prev: number; betterWhen?: 'up' | 'down' }) {
  const { cur, prev, betterWhen = 'up' } = props;
  const d = pctDelta(cur, prev);
  if (d === null) return null;
  if (Math.abs(d) < 0.05) {
    return (
      <Typography.Text type="secondary" style={{ fontSize: 12, marginInlineStart: 6 }}>
        持平
      </Typography.Text>
    );
  }
  const better = betterWhen === 'up' ? d > 0 : d < 0;
  const mag = Math.abs(d);
  return (
    <span style={{ color: better ? TONE.success : TONE.danger, fontSize: 12, marginInlineStart: 6 }}>
      {d > 0 ? '↑' : '↓'}
      {mag < 10 ? mag.toFixed(1) : Math.round(mag)}%
    </span>
  );
}
