// 平台总览页（对标 OpenOcta overview + usage widgets）：统计卡行 + 7 日趋势双图 +
// 资产健康栅格 + 最近审计事件。30s 轮询（页面隐藏时暂停）；资产卡点击跳对应资产页。
import { Alert, Card, Col, List, Row, Statistic, Typography } from 'antd';
import {
  CloudServerOutlined,
  ExclamationCircleFilled,
  KeyOutlined,
  PlayCircleOutlined,
  SafetyCertificateOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { useEffect, useState } from 'react';
import * as overviewApi from '../../api/overview';
import type { OverviewAssetsView, OverviewView } from '../../types/api';
import type { ChartSpecVM } from '../../types/domain';
import { useAssetNav } from '../../store/assetNavStore';
import { BarChart } from '../charts/BarChart';
import { LineChart } from '../charts/LineChart';
import { BianqueEmpty } from '../shared/BianqueEmpty';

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
  { face: 'skills', label: '技能', icon: <ThunderboltOutlined />, view: 'skills', total: (a) => a.skills, detail: () => 'SKILL.md 名册' },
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

export function OverviewView() {
  const navigate = useAssetNav((s) => s.navigate);
  const [data, setData] = useState<OverviewView | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    let timer: ReturnType<typeof setInterval> | null = null;
    const fetchOnce = () => {
      if (document.hidden) return;
      void overviewApi
        .getOverview()
        .then((r) => {
          if (!alive) return;
          setData(r);
          setError(null);
        })
        .catch((e) => alive && setError(e instanceof Error ? e.message : '总览加载失败'));
    };
    fetchOnce();
    timer = setInterval(fetchOnce, POLL_MS);
    return () => {
      alive = false;
      if (timer) clearInterval(timer);
    };
  }, []);

  if (error && !data) {
    return (
      <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
        <Alert type="error" showIcon message="总览加载失败" description={error} />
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
  // mock 诚实化：后端 /overview 透出 LLM 链路真实形态（types/api.ts 由 chains 批次在改，
  // 此处以局部交叉类型接住新字段，避免撞文件）。
  const llm = (data as OverviewView & { llm?: { mock: boolean; model?: string } }).llm;

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: 16 }}>
      {llm?.mock && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          message={`MOCK 模式：LLM 未配置（缺 API key）或显式 BQ_LLM_MOCK=1（模型 ${llm.model ?? 'mock-model'}），报告为占位数据，不代表真实诊断`}
          description="配置 llm.api_key_env 对应的环境变量后重启即为真实模式；占位报告仅供链路演示。"
        />
      )}
      {a.degraded && a.degraded.length > 0 && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          message={`部分资产面聚合降级（计 0）：${a.degraded.join('、')}`}
          description="对应资产面读取失败，其余数据不受影响；恢复后自动刷新。"
        />
      )}
      <Row gutter={[12, 12]}>
        <Col xs={12} md={6}>
          <Card size="small">
            <Statistic
              title="累计会话"
              value={data.sessions.total}
              suffix={<Typography.Text type="secondary" style={{ fontSize: 12 }}>{`今日 +${data.sessions.today}`}</Typography.Text>}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              活跃 {data.sessions.active} · 待审批 {data.sessions.waiting_approval} · 失败 {data.sessions.failed}
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card size="small">
            <Statistic title="7 日成本" value={fmtCost(data.usage.cost_usd)} />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {data.usage.sessions_7d} 会话 · {(data.usage.prompt_tokens + data.usage.completion_tokens).toLocaleString()} tokens
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card
            size="small"
            hoverable
            onClick={() => navigate('approvals')}
            style={data.approvals_pending > 0 ? { borderColor: '#d48806' } : undefined}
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
          <Card size="small">
            <Statistic title="LLM 调用（7 日）" value={data.usage.llm_calls} />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              最近 7 日窗口：{new Date(data.usage.since).toLocaleDateString()}
            </Typography.Text>
          </Card>
        </Col>
      </Row>

      <Row gutter={[12, 12]} style={{ marginTop: 12 }}>
        <Col xs={24} md={12}>
          <Card size="small" title="7 日会话趋势">
            <LineChart spec={lineSpec('会话', data.trend.map((t) => ({ date: t.date, v: t.sessions })), '个')} />
          </Card>
        </Col>
        <Col xs={24} md={12}>
          <Card size="small" title="7 日 Token 消耗">
            <LineChart spec={lineSpec('Token', data.trend.map((t) => ({ date: t.date, v: t.tokens })))} />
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

      <Card size="small" title="最近审计事件" style={{ marginTop: 12 }}>
        {data.recent_audit.length === 0 ? (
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
                    {new Date(e.created_at).toLocaleString()}
                  </span>
                  <span className="mono">{e.type}</span>
                </span>
              </List.Item>
            )}
          />
        )}
      </Card>
    </div>
  );
}
