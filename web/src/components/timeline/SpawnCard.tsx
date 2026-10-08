// 派工进行式卡（批次二百四十一，R4 笼子四「进行中 spawn」卡）：dispatch_agent 单派与
// dispatch_explore 勘探路的起止显形——被派子任务无独立 bq_step（笼子 2 子面独立执行），
// 本卡是其时间线上的唯一显形点。started 建卡进行态（spinner），finished 按 spawn_id
// 收口成/败/超时 + 耗时；派工指令/勘探命题为一行摘要（悬停看全量与归属链）。
import { Card, Space, Tag, Tooltip, Typography } from 'antd';
import { CheckCircleFilled, CloseCircleFilled, RobotOutlined, SyncOutlined } from '@ant-design/icons';

const STATUS_LABEL: Record<string, { color: string; label: string }> = {
  ok: { color: '#52c41a', label: '完成' },
  error: { color: '#ff4d4f', label: '失败' },
  timeout: { color: '#ff4d4f', label: '超时' },
};

function fmtLatency(ms?: number): string {
  if (ms === undefined) return '';
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}

export function SpawnCard(props: {
  caller: string;
  target: string;
  mode: string; // single=dispatch_agent 单派 | explore=dispatch_explore 勘探路
  detail: string;
  host?: string;
  cluster?: string;
  running: boolean;
  status?: string;
  latencyMs?: number;
  error?: string;
}) {
  const { caller, target, mode, detail, host, cluster, running, status, latencyMs, error } = props;
  const short = target.includes('/') ? target.slice(target.lastIndexOf('/') + 1) : target;
  const st = status ? STATUS_LABEL[status] ?? { color: '#ff4d4f', label: status } : undefined;
  const title = `${caller || '（归属未知）'} → ${target || '（目标缺失）'}${host ? ` · ${host}` : ''}${cluster ? ` · 集群 ${cluster}` : ''}`;
  return (
    <Card size="small">
      <Tooltip title={detail ? `派工内容：${detail}\n归属：${title}${error ? `\n错误：${error}` : ''}` : title}>
        <Space wrap size={6} align="center">
          <RobotOutlined style={{ color: '#13c2c2' }} />
          <span style={{ fontSize: 13 }}>
            派工 <b>{short}</b>
            {mode === 'explore' && <Tag style={{ marginLeft: 6, marginRight: 0, fontSize: 11 }}>勘探</Tag>}
          </span>
          {running ? (
            <Tag color="processing" icon={<SyncOutlined spin />} style={{ marginRight: 0, fontSize: 11 }}>
              进行中
            </Tag>
          ) : st ? (
            <Space size={4} align="center">
              {st.color === '#52c41a' ? (
                <CheckCircleFilled style={{ color: st.color, fontSize: 13 }} />
              ) : (
                <CloseCircleFilled style={{ color: st.color, fontSize: 13 }} />
              )}
              <Typography.Text style={{ fontSize: 12, color: st.color }}>{st.label}</Typography.Text>
              {latencyMs !== undefined && (
                <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                  {fmtLatency(latencyMs)}
                </Typography.Text>
              )}
            </Space>
          ) : (
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              已收口
            </Typography.Text>
          )}
        </Space>
      </Tooltip>
      {(detail || error) && (
        <Typography.Paragraph
          type="secondary"
          ellipsis={{ rows: 1 }}
          style={{ marginBottom: 0, marginTop: 4, fontSize: 12 }}
        >
          {detail || error}
        </Typography.Paragraph>
      )}
    </Card>
  );
}
