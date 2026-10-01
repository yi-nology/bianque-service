// 用量/成本报表卡（批次八十七，admin）：按日/按创建者/按模型三张紧凑表，
// 数据源 /overview/usage-report（bq_session 聚合列 + llm_usage 事件）。
import { Card, Table, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useEffect, useState } from 'react';
import { getUsageReport, humanSize, type UsageCreatorRow, type UsageDailyRow, type UsageModelRow, type UsageReport } from '../../api/usage';

export function UsageReportCard({ isAdmin }: { isAdmin: boolean }) {
  const [report, setReport] = useState<UsageReport | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!isAdmin) return;
    void getUsageReport(7)
      .then(setReport)
      .catch(() => setFailed(true)); // 非投影面失败静默（卡不出现即是语义）
  }, [isAdmin]);

  if (!isAdmin || failed) return null;

  const dayCols: ColumnsType<UsageDailyRow> = [
    { title: '日期', dataIndex: 'date', width: 110 },
    { title: '会话', dataIndex: 'sessions', width: 70 },
    { title: 'Tokens', width: 110, render: (_, r) => humanSize(r.prompt_tokens + r.completion_tokens) },
    { title: '成本', dataIndex: 'cost_usd', width: 90, render: (v: number) => (v > 0 ? `$${v.toFixed(4)}` : '—') },
  ];
  const creatorCols: ColumnsType<UsageCreatorRow> = [
    { title: '创建者', dataIndex: 'creator', ellipsis: true },
    { title: '会话', dataIndex: 'sessions', width: 70 },
    { title: 'Tokens', width: 110, render: (_, r) => humanSize(r.prompt_tokens + r.completion_tokens) },
  ];
  const modelCols: ColumnsType<UsageModelRow> = [
    { title: '模型', dataIndex: 'model', ellipsis: true },
    { title: '调用', dataIndex: 'calls', width: 70 },
    { title: 'Tokens', width: 110, render: (_, r) => humanSize(r.prompt_tokens + r.completion_tokens) },
  ];

  const title = (
    <Typography.Text style={{ fontSize: 14 }}>
      用量与成本
      <Typography.Text type="secondary" style={{ fontSize: 11, marginInlineStart: 8 }}>
        近 {report?.days ?? 7} 天（会话聚合 + llm_usage 事件）
      </Typography.Text>
    </Typography.Text>
  );

  return (
    <Card size="small" title={title}>
      <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 6 }}>
        按日
      </Typography.Text>
      <Table size="small" rowKey="date" columns={dayCols} dataSource={report?.daily ?? []} pagination={false} />
      <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', margin: '10px 0 6px' }}>
        按创建者（Top 10）
      </Typography.Text>
      <Table size="small" rowKey="creator" columns={creatorCols} dataSource={report?.by_creator ?? []} pagination={false} />
      {(report?.by_model.length ?? 0) > 0 && (
        <>
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', margin: '10px 0 6px' }}>
            按模型（Top 10）
          </Typography.Text>
          <Table size="small" rowKey="model" columns={modelCols} dataSource={report?.by_model ?? []} pagination={false} />
        </>
      )}
    </Card>
  );
}
