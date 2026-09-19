// 结论合议卡：逐份裁决徽章（采信绿/存疑黄/否决红），失败跳过态灰显。
// STANCE_META 导出复用（ReportCard 报告尾部裁决区块同词表，勿再散抄英文原值）。
import { Tag, Typography } from 'antd';

export const STANCE_META: Record<string, { color: string; label: string }> = {
  adopt: { color: 'green', label: '采信' },
  dispute: { color: 'orange', label: '存疑' },
  reject: { color: 'red', label: '否决' },
};

export default function VerdictCard({ node }: { node: { kind: 'verdict'; stances: { agent: string; stance: string; reason?: string }[]; confidence: string; ev: { payload?: Record<string, unknown> } } }) {
  const skipped = typeof node.ev.payload?.skipped === 'string' ? node.ev.payload.skipped : '';
  if (skipped) {
    return <Typography.Text type="secondary">合议跳过（{skipped}）——按聚合结论输出</Typography.Text>;
  }
  return (
    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, alignItems: 'center' }}>
      <Typography.Text strong>结论合议</Typography.Text>
      {node.stances.map((s, idx) => {
        const meta = STANCE_META[s.stance] ?? { color: 'default', label: s.stance };
        return (
          <Tag key={`${s.agent}-${idx}`} color={meta.color} title={s.reason} style={{ marginRight: 0 }}>
            {meta.label}·{s.agent}
          </Tag>
        );
      })}
      {node.confidence && <Tag color="cyan" style={{ marginRight: 0 }}>综合置信度 {node.confidence}</Tag>}
    </div>
  );
}
