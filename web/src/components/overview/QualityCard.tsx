// 总览合议质量卡（洞察面）：合议次数与冲突/跳过/高置信摘要。
// 根元素用 .bq-insight-cell（flex 单元）而非 antd Col——洞察面改为 flex 自适应
// 栅格后，末行卡片靠 flex-grow 撑满（Col 固定跨度做不到，批次四百六十九）。
import { Card, Statistic, Typography } from 'antd';
import type { OverviewQualityView } from '../../types/api';

// 合议质量卡：total=0 显空态；>0 显合议次数 + 冲突率一行摘要。
export function QualityCard(props: { quality: OverviewQualityView }) {
  const { quality } = props;
  return (
    <div className="bq-insight-cell">
      <Card size="small" title="合议质量" style={{ height: '100%' }}>
        {quality.total === 0 ? (
          <Typography.Text type="secondary">窗口内无合议记录（多专家诊断自动触发）</Typography.Text>
        ) : (
          <Statistic title="合议次数" value={quality.total} />
        )}
        {quality.total > 0 && (
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
            冲突 {quality.conflicts}（{quality.conflict_rate.toFixed(1)}%）· 跳过 {quality.skipped} · 高置信 {quality.high_confidence}
          </Typography.Text>
        )}
      </Card>
    </div>
  );
}
