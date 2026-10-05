// 用量/成本报表卡（批次八十七，admin）：按日/按创建者/按模型三张紧凑表——批次一百五十二
// 起改 Segmented 单表切换（原三表纵排把 admin 面压出两屏外），数据源不变：
// /overview/usage-report（bq_session 聚合列 + llm_usage 事件）。
import { Card, Segmented, Table, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useEffect, useState } from 'react';
import { getUsageReport, humanSize, type UsageCreatorRow, type UsageDailyRow, type UsageModelRow, type UsageReport } from '../../api/usage';

type ReportSeg = 'daily' | 'creator' | 'model';

const SEG_OPTIONS: { label: string; value: ReportSeg }[] = [
  { label: '按日', value: 'daily' },
  { label: '按创建者', value: 'creator' },
  { label: '按模型', value: 'model' },
];

export function UsageReportCard({ isAdmin }: { isAdmin: boolean }) {
  const [report, setReport] = useState<UsageReport | null>(null);
  const [failed, setFailed] = useState(false);
  const [seg, setSeg] = useState<ReportSeg>('daily');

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
  // 无模型数据（llm_usage 事件缺位）时该段收起——与旧纵排的条件渲染同语义。
  const options = SEG_OPTIONS.filter((o) => o.value !== 'model' || (report?.by_model.length ?? 0) > 0);
  const active = options.some((o) => o.value === seg) ? seg : 'daily';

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
      <Segmented size="small" block options={options} value={active} onChange={(v) => setSeg(v as ReportSeg)} style={{ marginBottom: 10 }} />
      {active === 'daily' && <Table size="small" rowKey="date" columns={dayCols} dataSource={report?.daily ?? []} pagination={false} />}
      {active === 'creator' && <Table size="small" rowKey="creator" columns={creatorCols} dataSource={report?.by_creator ?? []} pagination={false} />}
      {active === 'model' && <Table size="small" rowKey="model" columns={modelCols} dataSource={report?.by_model ?? []} pagination={false} />}
    </Card>
  );
}
