// 总览失败归因卡（洞察面）：关键词启发式分桶计数，整卡点击跳会话列表。
// 根元素用 .bq-insight-cell（flex 单元）而非 antd Col——洞察面改为 flex 自适应
// 栅格后，末行卡片靠 flex-grow 撑满（Col 固定跨度做不到，批次四百六十九）。
import { Card, Typography } from 'antd';
import type { OverviewFailuresView } from '../../types/api';
import { FAILURE_LABELS } from './overviewConstants';

// 失败归因卡：total=0 显空态；否则分桶计数横排（标签走中文映射，未识别 key 原样显形）。
export function FailureAttributionCard(props: { failures: OverviewFailuresView; onOpenSessions: () => void }) {
  const { failures, onOpenSessions } = props;
  return (
    <div className="bq-insight-cell">
      <Card size="small" title="失败归因" hoverable onClick={onOpenSessions} style={{ height: '100%' }}>
        {failures.total === 0 ? (
          <Typography.Text type="secondary">窗口内无失败会话</Typography.Text>
        ) : (
          <>
            <Typography.Text style={{ fontSize: 13 }}>
              {failures.total} 次失败
              <Typography.Text type="secondary" style={{ fontSize: 11, marginInlineStart: 8 }}>
                关键词启发式分桶，点击看会话明细
              </Typography.Text>
            </Typography.Text>
            <div style={{ marginTop: 6, display: 'flex', flexWrap: 'wrap', gap: '4px 12px' }}>
              {failures.buckets.map((b) => (
                <Typography.Text key={b.key} style={{ fontSize: 12 }}>
                  {FAILURE_LABELS[b.key] ?? b.key} <b>{b.n}</b>
                </Typography.Text>
              ))}
            </div>
          </>
        )}
      </Card>
    </div>
  );
}
