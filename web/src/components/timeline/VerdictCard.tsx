// 结论合议卡：逐份裁决徽章（采信绿/存疑黄/否决红），失败跳过态灰显。
// 批次一百三十一：补触发门/校准钳制/漏裁补记标记（payload 人话化词表在 utils/vocab）。
// 立场词表在 utils/vocab（VERDICT_STANCE_META），ReportCard 报告尾部裁决区块同词表。
import { Tag, Typography } from 'antd';
import { VERDICT_CALIBRATION_META, VERDICT_STANCE_META, VERDICT_TRIGGER_META, confidencePlain } from '../../utils/vocab';

export default function VerdictCard({ node }: { node: { kind: 'verdict'; stances: { agent: string; stance: string; reason?: string }[]; confidence: string; trigger?: string; calibration?: string; coverageGap?: string[]; ev: { payload?: Record<string, unknown> } } }) {
  const skipped = typeof node.ev.payload?.skipped === 'string' ? node.ev.payload.skipped : '';
  if (skipped) {
    return <Typography.Text type="secondary">合议跳过（{skipped}）——按聚合结论输出</Typography.Text>;
  }
  const triggerLabel = node.trigger ? VERDICT_TRIGGER_META[node.trigger] : undefined;
  const calibration = node.calibration ? VERDICT_CALIBRATION_META[node.calibration] : undefined;
  return (
    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, alignItems: 'center' }}>
      <Typography.Text strong>结论合议</Typography.Text>
      {triggerLabel && <Tag color="geekblue" style={{ marginRight: 0 }}>触发：{triggerLabel}</Tag>}
      {node.stances.map((s, idx) => {
        const meta = VERDICT_STANCE_META[s.stance] ?? { color: 'default', label: s.stance };
        return (
          <Tag key={`${s.agent}-${idx}`} color={meta.color} title={s.reason} style={{ marginRight: 0 }}>
            {meta.label}·{s.agent}
          </Tag>
        );
      })}
      {node.confidence && <Tag color="cyan" style={{ marginRight: 0 }}>综合置信度 {confidencePlain(node.confidence, node.confidence)}</Tag>}
      {calibration && <Tag color={calibration.color} style={{ marginRight: 0 }}>{calibration.label}</Tag>}
      {Array.isArray(node.coverageGap) && node.coverageGap.length > 0 && (
        <Tag color="gold" title={`引擎从严按存疑补记：${node.coverageGap.join('、')}`} style={{ marginRight: 0 }}>
          漏裁补记·{node.coverageGap.length}
        </Tag>
      )}
    </div>
  );
}
