// 总览 = 行动台 + 洞察台（批次一百五十八行业差距清偿，行动台布局延续批次一百五十二）：
// 快速发起 + 待审批/会话动态（成功率+同环比）/LLM 时延/成本（同环比+烧速）四张 KPI 卡；
// 趋势卡指标四切（会话/失败/Tokens/成本）+ 窗口切换器（7/14/30，localStorage 持久化）；
// 失败归因（启发式分桶明示）/实时活动流（SSE）/合议质量三张洞察卡全角色可见（属主口径）；
// admin 追加：用量报表（四段+团队段+CSV 导出）、告警动态、资产健康、审计（展开态持久化）。
// 30s 轮询（页面隐藏时暂停）+ 手动刷新；资产卡点击跳对应资产页。
import { Button, Card, Col, Collapse, List, Row, Segmented, Statistic, Tooltip, Typography } from 'antd';
import { fmtDateTime, fmtRelative } from '../../utils/datetime';
import { fmtDurMin, pctDelta } from '../../utils/overview';
import {
  AlertOutlined,
  CloudServerOutlined,
  ExclamationCircleFilled,
  KeyOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { useState } from 'react';
import * as overviewApi from '../../api/overview';
import type { OverviewAssetsView, OverviewView } from '../../types/api';
import type { ActivityItem } from '../../hooks/useOverviewActivity';
import { useOverviewActivity } from '../../hooks/useOverviewActivity';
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
type TrendMetric = 'sessions' | 'failed' | 'tokens' | 'cost';
type WindowDays = 7 | 14 | 30;

// 布局偏好持久化（隐私模式静默降级，与诊断大脑基线样本同纪律）。
function lsGet(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
function lsSet(key: string, val: string): void {
  try {
    localStorage.setItem(key, val);
  } catch {
    /* ignore */
  }
}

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

// 失败归因分桶中文标签（后端 classifyFailure 关键词启发式，口径在卡内明示）。
const FAILURE_LABELS: Record<string, string> = {
  budget: '预算/配额',
  timeout: '超时',
  rate_limit: '限流',
  auth: '认证/鉴权',
  tool_mcp: '工具/MCP',
  network: '网络',
  llm: 'LLM 调用',
  other: '其他',
};

// 活动流事件类型中文标签（repo.ActivityTypes 高信号族）。
const ACTIVITY_LABELS: Record<string, string> = {
  session_created: '开始诊断',
  session_finished: '会话收尾',
  alert_received: '告警接入',
  approval_requested: '审批提请',
  approval_decided: '审批裁定',
  approval_expired: '审批超时',
  verdict_judged: '结论合议',
  report_violation: '报告违规',
  remediation_executed: '受审执行',
  execution_degraded: '执行降级',
  clarify_asked: '目标追问',
  queue_abandoned: '队列弃单',
  mcp_pool_error: 'MCP 池异常',
};

const SEVERITY_COLORS: Record<string, string> = { critical: '#ff4d4f', warning: '#d48806', info: '#1677ff' };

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

// DeltaBadge 同环比小徽标：↑x% 绿 / ↓x% 红 / 持平；betterWhen 控制方向好坏
// （成本类降=好）。无基线（prev=0）不渲染。
function DeltaBadge(props: { cur: number; prev: number; betterWhen?: 'up' | 'down' }) {
  const { cur, prev, betterWhen = 'up' } = props;
  const d = pctDelta(cur, prev);
  if (d === null) return null;
  if (Math.abs(d) < 0.05) {
    return (
      <Typography.Text type="secondary" style={{ fontSize: 12, marginInlineStart: 6 }}>
        持平
      </Typography.Text>
    );
  }
  const better = betterWhen === 'up' ? d > 0 : d < 0;
  const mag = Math.abs(d);
  return (
    <span style={{ color: better ? '#52c41a' : '#ff4d4f', fontSize: 12, marginInlineStart: 6 }}>
      {d > 0 ? '↑' : '↓'}
      {mag < 10 ? mag.toFixed(1) : Math.round(mag)}%
    </span>
  );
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

// 活动流行：级别色点 + 类型标签 + 会话标题 + 相对时间，行点击直达会话。
function ActivityRowView({ e, onOpen }: { e: ActivityItem; onOpen: (id: string) => void }) {
  const levelColor = e.level === 'error' ? '#ff4d4f' : e.level === 'warn' ? '#d48806' : '#52c41a';
  return (
    <List.Item style={{ padding: '4px 0', cursor: e.session_id ? 'pointer' : 'default' }} onClick={() => e.session_id && onOpen(e.session_id)}>
      <div style={{ width: '100%', display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
        <span style={{ width: 7, height: 7, borderRadius: '50%', background: levelColor, flexShrink: 0 }} />
        <span style={{ flexShrink: 0, fontSize: 12, color: 'var(--text-secondary)', minWidth: 64 }}>{ACTIVITY_LABELS[e.type] ?? e.type}</span>
        <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: 13 }}>
          {e.title || e.session_id}
        </span>
        <span style={{ flexShrink: 0, fontSize: 11, color: 'var(--text-secondary)' }}>{fmtRelative(e.created_at, Date.now(), '')}</span>
      </div>
    </List.Item>
  );
}

export function OverviewView() {
  const navigate = useAssetNav((s) => s.navigate);
  const openSession = useAssetNav((s) => s.openSession);
  const openCreate = useCreateSessionStore((s) => s.openWith);
  const sessions = useSessionStore((s) => s.sessions);
  const [data, setData] = useState<OverviewView | null>(null);
  const [error, setError] = useState<string | null>(null);
  // 布局偏好（批次一百五十八）：窗口/趋势指标/审计展开态 localStorage 持久化
  const [days, setDays] = useState<WindowDays>(() => {
    const v = Number(lsGet('bq.overview.days'));
    return v === 14 || v === 30 ? v : 7;
  });
  const [metric, setMetric] = useState<TrendMetric>(() => {
    const v = lsGet('bq.overview.trendMetric');
    return v === 'failed' || v === 'tokens' || v === 'cost' ? v : 'sessions';
  });
  const [auditOpen, setAuditOpen] = useState<string[]>(() => (lsGet('bq.overview.auditOpen') === '1' ? ['audit'] : []));
  // 资产健康/审计面板是平台运营面（后端对非 admin 已不返回），前端同步不渲染
  const isAdmin = useAuthStore((s) => s.role === 'admin');
  // 实时活动流（SSE；非 admin 后端按属主过滤）
  const { items: activity, connected: activityConnected } = useOverviewActivity(true);

  const { trigger: refresh } = usePolling(
    () => {
      void overviewApi
        .getOverview(days)
        .then((r) => {
          setData(r);
          setError(null);
        })
        .catch((e) => setError(errMsg(e, '总览加载失败')));
    },
    POLL_MS,
    { whenHidden: false, deps: [days] },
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
  const u = data.usage;
  const ses = data.sessions;
  const sesExt = data.sessions_ext; // 可靠性扩展（批次一百五十八）
  const uExt = data.usage_ext; // 同环比/诊断负荷扩展
  const latency = data.latency;
  const quality = data.quality;
  const failures = data.failures;
  const alerts = data.alerts;

  // 趋势指标点集：failed 走失败归因逐日曲线（与趋势同日期轴），其余走趋势行。
  const trendPoints =
    metric === 'failed'
      ? (failures?.daily ?? []).map((d) => ({ date: d.date, v: d.failed }))
      : data.trend.map((t) => ({
          date: t.date,
          v: metric === 'sessions' ? t.sessions : metric === 'tokens' ? t.tokens : t.cost_usd,
        }));
  const metricSpec =
    metric === 'sessions'
      ? lineSpec('会话', trendPoints, '个')
      : metric === 'failed'
        ? lineSpec('失败', trendPoints, '个')
        : metric === 'tokens'
          ? lineSpec('Tokens', trendPoints)
          : lineSpec('成本', trendPoints);
  const todayCost = data.trend.length > 0 ? data.trend[data.trend.length - 1].cost_usd : 0;
  const successRateLabel =
    sesExt && sesExt.completed > 0 ? `${sesExt.success_rate.toFixed(1)}%` : '—';

  const pickMetric = (v: TrendMetric) => {
    setMetric(v);
    lsSet('bq.overview.trendMetric', v);
  };
  const pickDays = (v: WindowDays) => {
    setDays(v);
    lsSet('bq.overview.days', String(v));
  };

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: 16 }}>
      <SystemStatusLine mock={!!llm?.mock} model={llm?.model} degraded={a.degraded ?? []} />

      {/* 窗口切换器 + 手动刷新（30s 轮询外的即时一拍） */}
      <div style={{ display: 'flex', justifyContent: 'flex-end', alignItems: 'center', gap: 8, marginBottom: 8 }}>
        <Segmented
          size="small"
          value={days}
          onChange={(v) => pickDays(v as WindowDays)}
          options={[
            { label: '7 天', value: 7 },
            { label: '14 天', value: 14 },
            { label: '30 天', value: 30 },
          ]}
        />
        <Tooltip title="立即刷新">
          <Button size="small" icon={<ReloadOutlined />} onClick={refresh} aria-label="刷新总览" />
        </Tooltip>
      </div>

      <Row gutter={[12, 12]}>
        <Col xs={24} md={4}>
          <Card size="small" title="快速发起">
            <Button type="primary" icon={<AlertOutlined />} onClick={() => openCreate()} block>
              发起诊断
            </Button>
            <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginTop: 6 }}>
              描述现象即可：分诊与目标识别自动完成
            </Typography.Text>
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
        <Col xs={12} md={5}>
          <Card size="small" hoverable onClick={() => navigate('sessions')} style={{ height: '100%' }}>
            <Statistic
              title="会话动态"
              value={ses.today}
              suffix={<Typography.Text type="secondary" style={{ fontSize: 12 }}>今日</Typography.Text>}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {days} 日成功率 {successRateLabel}
              {sesExt && sesExt.completed > 0 && <DeltaBadge cur={sesExt.success_rate} prev={sesExt.success_rate_prev} />}
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
              进行中 {ses.active} · 累计 {ses.total}，点击查看
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={4}>
          <Card size="small" style={{ height: '100%' }}>
            <Statistic
              title="LLM 时延"
              value={latency && latency.samples > 0 ? latency.p50_ms : '—'}
              suffix={latency && latency.samples > 0 ? <Typography.Text type="secondary" style={{ fontSize: 12 }}>ms p50</Typography.Text> : undefined}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {latency && latency.samples > 0 ? `p95 ${latency.p95_ms} ms · ${latency.samples} 样本` : '窗口内无 LLM 调用'}
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={7}>
          <Card size="small" style={{ height: '100%' }}>
            <Statistic
              title={`${days} 日成本`}
              value={fmtCost(u.cost_usd)}
              suffix={uExt && <DeltaBadge cur={u.cost_usd} prev={uExt.cost_usd_prev} betterWhen="down" />}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              今日 {fmtCost(todayCost)} · 日均 {fmtCost(u.cost_usd / days)} · {u.sessions_7d} 会话 ·{' '}
              {(u.prompt_tokens + u.completion_tokens).toLocaleString()} tokens
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
              诊断负荷 {fmtDurMin(uExt?.duration_min ?? 0)}（终态会话时长合计）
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
                <List.Item style={{ padding: '6px 0', cursor: 'pointer' }} onClick={() => openSession(s.session_id)}>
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
          <Card
            size="small"
            title={`${days} 日趋势`}
            extra={
              <Segmented
                size="small"
                value={metric}
                onChange={(v) => pickMetric(v as TrendMetric)}
                options={[
                  { label: '会话', value: 'sessions' },
                  { label: '失败', value: 'failed' },
                  { label: 'Tokens', value: 'tokens' },
                  { label: '成本', value: 'cost' },
                ]}
              />
            }
          >
            <LineChart spec={metricSpec} />
          </Card>
        </Col>
      </Row>

      {/* 洞察面三卡（全角色，属主口径；nil=取数失败整卡隐藏） */}
      <Row gutter={[12, 12]} style={{ marginTop: 12 }}>
        {failures && (
          <Col xs={24} md={8}>
            <Card size="small" title="失败归因" hoverable onClick={() => navigate('sessions')}>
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
          </Col>
        )}
        <Col xs={24} md={8}>
          <Card
            size="small"
            title={
              <span>
                实时活动
                <Tooltip title={activityConnected ? 'SSE 已连接，事件实时推送' : '连接中/断线，自动重连'}>
                  <span
                    style={{
                      display: 'inline-block', width: 8, height: 8, borderRadius: '50%', marginLeft: 8,
                      background: activityConnected ? '#52c41a' : '#d9d9d9', verticalAlign: 'middle',
                    }}
                  />
                </Tooltip>
              </span>
            }
          >
            <List
              size="small"
              dataSource={activity}
              locale={{ emptyText: '暂无活动——发起诊断后此处实时滚动生命周期/审批/告警/合议事件' }}
              renderItem={(e) => <ActivityRowView e={e} onOpen={openSession} />}
            />
          </Card>
        </Col>
        {quality && (
          <Col xs={24} md={8}>
            <Card size="small" title="合议质量">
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
        )}
      </Row>

      {data.agent_dist && data.agent_dist.length > 0 && (
        <Card size="small" title={`专家调用分布（${days} 日）`} style={{ marginTop: 12 }}>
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

      {isAdmin && alerts && (
        <Card size="small" title={`告警动态（${days} 日）`} style={{ marginTop: 12 }}>
          {alerts.total === 0 ? (
            <Typography.Text type="secondary">窗口内无告警接入</Typography.Text>
          ) : (
            <>
              <Typography.Text style={{ fontSize: 13 }}>
                {alerts.total} 条
                <Typography.Text style={{ fontSize: 12, marginInlineStart: 12, color: SEVERITY_COLORS.critical }}>
                  critical {alerts.critical}
                </Typography.Text>
                <Typography.Text style={{ fontSize: 12, marginInlineStart: 12, color: SEVERITY_COLORS.warning }}>
                  warning {alerts.warning}
                </Typography.Text>
                <Typography.Text style={{ fontSize: 12, marginInlineStart: 12, color: SEVERITY_COLORS.info }}>
                  info {alerts.info}
                </Typography.Text>
              </Typography.Text>
              <List
                size="small"
                dataSource={alerts.recent}
                style={{ marginTop: 6 }}
                renderItem={(al) => (
                  <List.Item
                    style={{ padding: '4px 0', cursor: al.session_id ? 'pointer' : 'default' }}
                    onClick={() => al.session_id && openSession(al.session_id)}
                  >
                    <div style={{ width: '100%', display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                      <span style={{ width: 8, height: 8, borderRadius: '50%', background: SEVERITY_COLORS[al.severity] ?? '#d9d9d9', flexShrink: 0 }} />
                      <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: 13 }}>
                        {al.title || '(无标题)'}
                      </span>
                      {al.host && (
                        <span className="mono" style={{ fontSize: 11, color: '#d48806', flexShrink: 0 }}>
                          {al.host}
                        </span>
                      )}
                      <span style={{ flexShrink: 0, fontSize: 11, color: 'var(--text-secondary)' }}>
                        {fmtRelative(al.created_at, Date.now(), '')}
                      </span>
                    </div>
                  </List.Item>
                )}
              />
            </>
          )}
        </Card>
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
          activeKey={auditOpen}
          onChange={(keys) => {
            const arr = Array.isArray(keys) ? keys : [keys];
            setAuditOpen(arr as string[]);
            lsSet('bq.overview.auditOpen', arr.length > 0 ? '1' : '0');
          }}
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
