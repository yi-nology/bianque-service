// 总览跟进率卡（洞察面，批次一百八十九 R5 第一步）：成功会话中终报携带 followups 的
// 占比——「本轮结论未闭环」端到端信号，链级条件回边（路线图 R5 二步）拍板数据源。
// 根元素用 .bq-insight-cell（flex 单元）而非 antd Col——洞察面改为 flex 自适应
// 栅格后，末行卡片靠 flex-grow 撑满（Col 固定跨度做不到，批次四百六十九）。
import { Card, Statistic, Typography } from 'antd';
import type { OverviewFollowupView } from '../../types/api';

export function FollowupCard(props: { followups: OverviewFollowupView }) {
  const { followups } = props;
  return (
    <div className="bq-insight-cell">
      <Card size="small" title="跟进率" style={{ height: '100%' }}>
        {followups.total === 0 ? (
          <Typography.Text type="secondary">窗口内无成功会话（有终报口径）</Typography.Text>
        ) : (
          <Statistic title="携带跟进项" value={followups.rate.toFixed(1)} suffix="%" />
        )}
        {followups.total > 0 && (
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
            {followups.with_followup} / {followups.total} 个成功会话结论未闭环（needs_followup）
          </Typography.Text>
        )}
      </Card>
    </div>
  );
}
