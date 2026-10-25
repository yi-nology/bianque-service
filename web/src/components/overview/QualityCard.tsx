// 总览合议质量卡（洞察面）：合议次数与冲突/跳过/高置信摘要。
import { Card, Col, Statistic, Typography } from 'antd';
import type { OverviewQualityView } from '../../types/api';

// 合议质量卡：total=0 显空态；>0 显合议次数 + 冲突率一行摘要。
export function QualityCard(props: { quality: OverviewQualityView }) {
  const { quality } = props;
  return (
    <Col xs={24} md={8}>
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
    </Col>
  );
}
