// 总览 = 行动台（spec 2026-09-19-console-workbench-simplify；批次一百五十二深度优化）：
// 快速发起（意图驱动——描述现象即自动分诊，无需选报障/巡检入口）+ 待办（待审批/会话动态）
// + 最近会话直达（行内相对时间），趋势/分布/资产健康次之；纯状态项已裁撤（LLM 调用卡、
// Token 趋势图），审计事件收进默认折叠。mock/资产降级收敛为一行紧凑系统状态：全正常不
// 渲染。30s 轮询（页面隐藏时暂停）；资产卡点击跳对应资产页。
import { Button, Card, Col, Collapse, List, Row, Space, Statistic, Tooltip, Typography } from 'antd';
import { fmtDateTime, fmtRelative } from '../../utils/datetime';
import {
  AlertOutlined,
  CloudServerOutlined,
  ExclamationCircleFilled,
  KeyOutlined,
  PlayCircleOutlined,
  SafetyCertificateOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { useState } from 'react';
import * as overviewApi from '../../api/overview';
import type { OverviewAssetsView, OverviewView } from '../../types/api';
import type { ChartSpecVM } from '../../types/domain';
import { useAssetNav } from '../../store/assetNavStore';
import { useAuthStore } from '../../store/authStore';
import { useCreateSessionStore } from '../../store/createSessionStore';
import { UsageReportCard } from './UsageReportCard';
import { useSessionStore } from '../../store/sessionStore';
import { BarChart } from '../charts/BarChart';
import { LineChart } from '../charts/LineChart';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { SessionStatusTag } from '../shared/StatusTag';
import { errMsg } from '../../api/client';
import { usePolling } from '../../hooks/usePolling';

const POLL_MS = 30_000;

type AssetNavView = 'experts' | 'skills' | 'mcp' | 'credentials' | 'automation';

// 资产健康卡：face 对应后端 degraded 数组元素名；detail 给出副标题（启用数等）。
const ASSET_CARDS: {
  face: string;
  label: string;
  icon: React.ReactNode;
  view: AssetNavView;
  total: (a: OverviewAssetsView) => number;
  detail: (a: OverviewAssetsView) => string;
}[] = [
  {
    face: 'experts',
    label: '专家',
    icon: <SafetyCertificateOutlined />,
    view: 'experts',
    total: (a) => a.experts_total,
    detail: (a) => `启用 ${a.experts_enabled} / ${a.experts_total}`,
  },
  { face: 'skills', label: '技能', icon: <ThunderboltOutlined />, view: 'skills', total: (a) => a.skills, detail: () => '当前名册' },
  {
    face: 'mcp',
    label: 'MCP',
    icon: <CloudServerOutlined />,
    view: 'mcp',
    total: (a) => a.mcp_total,
    detail: (a) => `启用 ${a.mcp_enabled} / ${a.mcp_total}`,
  },
  { face: 'credentials', label: '凭证', icon: <KeyOutlined />, view: 'credentials', total: (a) => a.credentials, detail: () => '加密落库实例' },
  { face: 'automations', label: '自动化', icon: <PlayCircleOutlined />, view: 'automation', total: (a) => a.automations_active, detail: () => '启用中的规则' },
];

function lineSpec(title: string, points: { date: string; v: number }[], unit?: string): Extract<ChartSpecVM, { kind: 'line' }> {
  return {
    kind: 'line',
    title,
    unit,
    series: [{ label: title, points: points.map((p) => ({ t: p.date, v: p.v })) }],
  };
}

function fmtCost(n: number): string {
  return `$${n.toFixed(n > 0 && n < 0.01 ? 4 : 2)}`;
}

// 系统状态紧凑条：只在异常时渲染；详情进 Tooltip（原两条 Alert 横幅的替代）。
function SystemStatusLine(props: { mock: boolean; model?: string; degraded: string[] }) {
  const { mock, model, degraded } = props;
  if (!mock && degraded.length === 0) return null;
  return (
    <div style={{ marginBottom: 12, display: 'flex', flexWrap: 'wrap', gap: 16, alignItems: 'center' }}>
      {mock && (
        <Tooltip title={`LLM 未配置（缺 API key）或显式 BQ_LLM_MOCK=1（模型 ${model ?? 'mock-model'}）：报告为占位数据，不代表真实诊断。配置 llm.api_key_env 对应环境变量后重启即为真实模式。`}>
          <Typography.Text type="warning" style={{ fontSize: 12, cursor: 'default' }}>
            ● 模拟模式（报告为占位数据）
          </Typography.Text>
        </Tooltip>
      )}
      {degraded.length > 0 && (
        <Tooltip title="对应资产面读取失败，其余数据不受影响；恢复后自动刷新。">
          <Typography.Text type="warning" style={{ fontSize: 12, cursor: 'default' }}>
            ● 资产聚合降级：{degraded.join('、')}（计 0）
          </Typography.Text>
        </Tooltip>
      )}
    </div>
  );
}

export function OverviewView() {
  const navigate = useAssetNav((s) => s.navigate);
  const openSession = useAssetNav((s) => s.openSession);
  const openCreate = useCreateSessionStore((s) => s.openWith);
  const sessions = useSessionStore((s) => s.sessions);
  const [data, setData] = useState<OverviewView | null>(null);
  const [error, setError] = useState<string | null>(null);
  // 资产健康/审计面板是平台运营面（后端对非 admin 已不返回），前端同步不渲染
  const isAdmin = useAuthStore((s) => s.role === 'admin');

  usePolling(
    () => {
      void overviewApi
        .getOverview()
        .then((r) => {
          setData(r);
          setError(null);
        })
        .catch((e) => setError(errMsg(e, '总览加载失败')));
    },
    POLL_MS,
    { whenHidden: false },
  );

  if (error && !data) {
    return (
      <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
        <Typography.Text type="danger">总览加载失败：{error}</Typography.Text>
      </div>
    );
  }
  if (!data) {
    return (
      <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
        <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 10 }}>
          <BianqueEmpty />
          <Typography.Text type="secondary">加载平台总览…</Typography.Text>
        </div>
      </div>
    );
  }

  const a = data.assets;
  const degradedSet = new Set(a.degraded ?? []);
  const llm = data.llm;

  const gotoSession = (id: string) => {
    openSession(id);
  };

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: 16 }}>
      <SystemStatusLine mock={!!llm?.mock} model={llm?.model} degraded={a.degraded ?? []} />

      <Row gutter={[12, 12]}>
        <Col xs={24} md={8}>
          <Card size="small" title="快速发起">
            <Space direction="vertical" size={8} style={{ width: '100%' }}>
              <Button type="primary" icon={<AlertOutlined />} onClick={() => openCreate()}>
                发起诊断
              </Button>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                描述现象即可：类型分诊与目标识别自动完成，识别不出会在会话里向你确认
              </Typography.Text>
            </Space>
          </Card>
        </Col>
        <Col xs={12} md={4}>
          <Card
            size="small"
            hoverable
            onClick={() => navigate('approvals')}
            style={{ height: '100%', ...(data.approvals_pending > 0 ? { borderColor: '#d48806' } : {}) }}
          >
            <Statistic
              title="待审批"
              value={data.approvals_pending}
              valueStyle={data.approvals_pending > 0 ? { color: '#d48806' } : undefined}
              prefix={data.approvals_pending > 0 ? <ExclamationCircleFilled /> : undefined}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {data.approvals_pending > 0 ? '点击进入审批中心' : '无挂起审批单'}
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card size="small" hoverable onClick={() => navigate('sessions')} style={{ height: '100%' }}>
            <Statistic
              title="会话动态"
              value={data.sessions.today}
              suffix={<Typography.Text type="secondary" style={{ fontSize: 12 }}>今日</Typography.Text>}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              进行中 {data.sessions.active} · 失败 {data.sessions.failed} · 累计 {data.sessions.total}，点击查看
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card size="small" style={{ height: '100%' }}>
            <Statistic title="7 日成本" value={fmtCost(data.usage.cost_usd)} />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {data.usage.sessions_7d} 会话 · {data.usage.llm_calls} 次调用 ·{' '}
              {(data.usage.prompt_tokens + data.usage.completion_tokens).toLocaleString()} tokens
            </Typography.Text>
          </Card>
        </Col>
      </Row>

      <Row gutter={[12, 12]} style={{ marginTop: 12 }}>
        <Col xs={24} md={14}>
          <Card
            size="small"
            title="最近会话"
            extra={<Typography.Link onClick={() => navigate('sessions')}>全部</Typography.Link>}
          >
            <List
              size="small"
              dataSource={sessions.slice(0, 8)}
              locale={{ emptyText: '暂无会话：点上方「发起诊断」开始第一次诊断' }}
              renderItem={(s) => (
                <List.Item style={{ padding: '6px 0', cursor: 'pointer' }} onClick={() => gotoSession(s.session_id)}>
                  <div style={{ width: '100%', display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                    <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: 13 }}>
                      {s.title || s.case_id}
                    </span>
                    {s.host && (
                      <span className="mono" style={{ fontSize: 11, color: '#d48806', flexShrink: 0 }}>
                        {s.host}
                      </span>
                    )}
                    <span style={{ flexShrink: 0, fontSize: 11, color: 'var(--text-secondary)' }}>
                      {fmtRelative(s.updated_at, Date.now(), '')}
                    </span>
                    <span style={{ flexShrink: 0 }}>
                      <SessionStatusTag status={s.status} />
                    </span>
                  </div>
                </List.Item>
              )}
            />
          </Card>
        </Col>
        <Col xs={24} md={10}>
          <Card size="small" title="7 日会话趋势">
            <LineChart spec={lineSpec('会话', data.trend.map((t) => ({ date: t.date, v: t.sessions })), '个')} />
          </Card>
        </Col>
      </Row>

      {data.agent_dist && data.agent_dist.length > 0 && (
        <Card size="small" title="专家调用分布（7 日）" style={{ marginTop: 12 }}>
          <BarChart
            spec={{
              kind: 'bar',
              title: '专家环节调用',
              series: [
                {
                  label: '调用次数',
                  points: data.agent_dist.map((d) => ({
                    t: d.key.includes('/') ? d.key.slice(d.key.lastIndexOf('/') + 1) : d.key,
                    v: d.n,
                  })),
                },
              ],
            }}
          />
        </Card>
      )}

      {isAdmin && (
        <div style={{ marginTop: 12 }}>
          <UsageReportCard isAdmin />
        </div>
      )}

      {isAdmin && (
        <Card size="small" title="资产健康" style={{ marginTop: 12 }}>
          <Row gutter={[12, 12]}>
            {ASSET_CARDS.map((c) => {
              const degraded = degradedSet.has(c.face);
              return (
                <Col xs={12} md={4} key={c.face}>
                  <Card size="small" hoverable onClick={() => navigate(c.view)} style={{ textAlign: 'center' }}>
                    <div style={{ fontSize: 18, marginBottom: 4 }}>
                      {c.icon} <b>{degraded ? '?' : c.total(a)}</b>
                    </div>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {degraded ? `${c.label}（降级）` : `${c.label} · ${c.detail(a)}`}
                    </Typography.Text>
                  </Card>
                </Col>
              );
            })}
          </Row>
        </Card>
      )}

      {isAdmin && (
        <Collapse
        ghost
        size="small"
        style={{ marginTop: 12 }}
        items={[
          {
            key: 'audit',
            label: '系统活动（审计）',
            children:
              data.recent_audit.length === 0 ? (
                <Typography.Text type="secondary">暂无审计事件</Typography.Text>
              ) : (
                <List
                  size="small"
                  dataSource={data.recent_audit}
                  renderItem={(e) => (
                    <List.Item style={{ padding: '4px 0' }}>
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 12 }}>
                        <span
                          style={{
                            width: 7,
                            height: 7,
                            borderRadius: '50%',
                            background: e.level === 'error' ? '#ff4d4f' : e.level === 'warn' ? '#d48806' : '#52c41a',
                          }}
                        />
                        <span className="mono" style={{ color: 'var(--text-secondary)' }}>
                          {fmtDateTime(e.created_at)}
                        </span>
                        <span className="mono">{e.type}</span>
                      </span>
                    </List.Item>
                  )}
                />
              ),
          },
        ]}
      />
      )}
    </div>
  );
}
