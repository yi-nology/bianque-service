// 风险等级标签：L1-L4 四级配色（L4 red / L3 orange / L2 gold / 其余 blue）。
import { Tag } from 'antd';

export function RiskTag({ level }: { level: number }) {
  const color = level >= 4 ? 'red' : level === 3 ? 'orange' : level === 2 ? 'gold' : 'blue';
  return (
    <Tag color={color} style={{ marginRight: 0 }}>
      L{level} {level >= 4 ? '高危' : level >= 3 ? '中危' : '低危'}
    </Tag>
  );
}
