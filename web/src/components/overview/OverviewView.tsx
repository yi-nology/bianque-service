// 总览 = 行动台 + 洞察台（批次一百五十八行业差距清偿，行动台布局延续批次一百五十二）：
// 快速发起 + 待审批/会话动态（成功率+同环比）/LLM 时延/成本（同环比+烧速）四张 KPI 卡；
// 趋势卡指标四切（会话/失败/Tokens/成本）+ 窗口切换器（7/14/30，localStorage 持久化）；
// 失败归因（启发式分桶明示）/实时活动流（SSE）/合议质量三张洞察卡全角色可见（属主口径）；
// admin 追加：用量报表（四段+团队段+CSV 导出）、告警动态、资产健康、审计（展开态持久化）。
// 30s 轮询（页面隐藏时暂停）+ 手动刷新；资产卡点击跳对应资产页。
// 本文件职责：取数编排（轮询/布局偏好持久化）+ 布局壳；常量表与卡片子组件见同目录拆分文件。
import { Button, Card, Col, List, Row, Segmented, Statistic, Tooltip, Typography } from 'antd';
import { fmtRelative } from '../../utils/datetime';
import { fmtDurMin } from '../../utils/overview';
import { AlertOutlined, ExclamationCircleFilled, ReloadOutlined } from '@ant-design/icons';
import { useState } from 'react';
import * as overviewApi from '../../api/overview';
import type { OverviewView } from '../../types/api';
import { useOverviewActivity } from '../../hooks/useOverviewActivity';
import { useAssetNav } from '../../store/assetNavStore';
import { useAuthStore } from '../../store/authStore';
import { UsageReportCard } from './UsageReportCard';
import { useSessionStore } from '../../store/sessionStore';
import { BarChart } from '../charts/BarChart';
import { LineChart } from '../charts/LineChart';
import { Sparkline } from '../charts/Sparkline';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { SessionStatusTag } from '../shared/StatusTag';
import { errMsg, isAuthError } from '../../api/client';
import { usePolling } from '../../hooks/usePolling';
import { lsGetString, lsSetString } from '../../utils/localStorage';
import { DeltaBadge } from '../shared/DeltaBadge';
import type { TrendMetric, WindowDays } from './overviewConstants';
import { fmtCost, lineSpec } from './overviewHelpers';
import { SystemStatusLine } from './SystemStatusLine';
import { ActivityFeed } from './ActivityFeed';
import { FailureAttributionCard } from './FailureAttributionCard';
import { QualityCard } from './QualityCard';
import { FollowupCard } from './FollowupCard';
import { RouteObserveCard } from './RouteObserveCard';
import { AlertsCard } from './AlertsCard';
import { RegionLoadCard } from './RegionLoadCard';
import { AssetHealthCard } from './AssetHealthCard';
import { ResourceGraphCard } from './ResourceGraphCard';
import { AuditCollapse } from './AuditCollapse';

const POLL_MS = 30_000;

// KPI_BODY KPI 卡的**等高 + 卡内基线对齐**（批次四百四五十）：卡体等高后，**卡内**
// 基线仍不齐——各卡内容行数不同（1 行 vs 3 行）⇒ 说明文字浮在中间、底部留白。
// ⇒ 说明文字 `marginTop:'auto'` 贴底 ⇒ 主数字同一水平线、说明同一底线。
//
// ⚠️ **两个坑（都是实弹踩出来的）**：
//  ① `styles` 是**语义化插槽**（root/header/body/…），不是任意 CSS 容器 ⇒ 必须写成
//     `{ root: {...}, body: {...} }`（写成扁平对象 TS 报 TS2559）。
//  ② body **不能**用 `height:100%`——Card 是 head+body 结构，body 占 100% 会连 head
//     一起超出卡体高度 ⇒ 内容被裁（实弹：说明文字直接消失）。⇒ 正确形态是
//     **root 纵向 flex + body `flex:1`**（占满 head 之外的剩余高度）。
// ⚠️ **antd Card 的语义插槽没有 `root`**（只有 header/body/extra/actions/title/cover，
//    见 antd/es/card/Card.d.ts 的 SemanticName）⇒ `styles.root` 既是 TS 错误、运行时
//    也被忽略 ⇒ **根元素的 flex 只能走 `style`**（style 落在 Card 根 div 上）。
const KPI_ROOT = { display: 'flex', flexDirection: 'column' } as const;
const KPI_BODY = {
  body: { flex: 1, display: 'flex', flexDirection: 'column' },
} as const;

export function OverviewView() {
  const navigate = useAssetNav((s) => s.navigate);
  const openSession = useAssetNav((s) => s.openSession);
  // 快速发起「对话」直回欢迎台空态（二百一十三），不再过新建表单弹窗
  const openWelcome = useAssetNav((s) => s.openWelcome);
  const sessions = useSessionStore((s) => s.sessions);
  const [data, setData] = useState<OverviewView | null>(null);
  const [error, setError] = useState<string | null>(null);
  // 未登录（匿名）不是「加载失败」：总览是身份面，401 已由 api/client 的 401 单一
  // 路径交给全局登录框处置。此前这里把 401 文案当错误红字钉在主区中央 ⇒ 匿名进总览
  // 只见「一行红字 + 85% 空白」，观感像页面坏了（批次五百零五实测在案）。
  const [needLogin, setNeedLogin] = useState(false);
  // 布局偏好（批次一百五十八）：窗口/趋势指标/审计展开态 localStorage 持久化
  const [days, setDays] = useState<WindowDays>(() => {
    const v = Number(lsGetString('bq.overview.days'));
    return v === 14 || v === 30 ? v : 7;
  });
  const [metric, setMetric] = useState<TrendMetric>(() => {
    const v = lsGetString('bq.overview.trendMetric');
    return v === 'failed' || v === 'tokens' || v === 'cost' ? v : 'sessions';
  });
  const [auditOpen, setAuditOpen] = useState<string[]>(() => (lsGetString('bq.overview.auditOpen') === '1' ? ['audit'] : []));
  // 资产健康/审计面板是平台运营面（后端对非 admin 已不返回），前端同步不渲染
  const isAdmin = useAuthStore((s) => s.role === 'admin');
  const role = useAuthStore((s) => s.role);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  // 实时活动流（SSE；非 admin 后端按属主过滤）
  const { items: activity, connected: activityConnected } = useOverviewActivity(true);

  const { trigger: refresh } = usePolling(
    () => {
      void overviewApi
        .getOverview(days)
        .then((r) => {
          setData(r);
          setError(null);
          setNeedLogin(false);
        })
        .catch((e) => {
          // 401 静默（等登录框接管）：不置 error，避免登录成功后仍挂着陈旧红字。
          if (isAuthError(e)) {
            setNeedLogin(true);
            return;
          }
          setError(errMsg(e, '总览加载失败'));
        });
    },
    POLL_MS,
    // role 进依赖 ⇒ 登录成功立即重拉（否则要等下一拍 30s，用户停在引导面上会以为没生效）。
    { whenHidden: false, deps: [days, role] },
  );

  if (needLogin && !data) {
    return (
      <div className="overview-gate">
        <BianqueEmpty />
        <Typography.Text strong style={{ fontSize: 15 }}>
          登录后查看平台运行态
        </Typography.Text>
        <Typography.Text type="secondary" className="overview-gate-desc">
          总览汇总会话、用量、告警与资产健康。匿名身份只用于发起提问，不读取平台数据。
        </Typography.Text>
        <Button type="primary" onClick={() => setLoginOpen(true)}>
          登录 / 注册
        </Button>
      </div>
    );
  }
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
  const llm = data.llm;
  const u = data.usage;
  const ses = data.sessions;
  const sesExt = data.sessions_ext; // 可靠性扩展（批次一百五十八）
  const uExt = data.usage_ext; // 同环比/诊断负荷扩展
  const latency = data.latency;
  const quality = data.quality;
  const followups = data.followups;
  const route = data.route; // 路由轨道观察（批次二百四十一）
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
    lsSetString('bq.overview.trendMetric', v);
  };
  const pickDays = (v: WindowDays) => {
    setDays(v);
    lsSetString('bq.overview.days', String(v));
  };

  return (
    <div className="page">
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

      {/* ⚠️ `align="stretch"`（批次四百四五十）：antd Row 的 Col 是 `display:block`
          （实测）⇒ **不 stretch** ⇒ 每个 Col 高度 = 自身内容高度 ⇒ Card 的
          `height:100%` 没有参照物 ⇒ 同排卡片**仍然不等高**（实测 118 vs 161）。
          ⇒ Row 必须显式 `align="stretch"`（默认 start），Col 才被拉到行高，
          Card 的 100% 才有意义。 */}
      <Row gutter={[12, 12]} align="stretch">
        {/* 快速发起（批次四百四十九布局修）：说明文案缩短——md=4（1/6 宽）放不下
            长句，antd 会在窄列里把中文逐字竖排（目视复核在案：「很难看」）。
            ⇒ 文案压到 8 字内，竖排退化不成问题。
            ⚠️ 批次四百六十九：本卡此前用 Card 的 `title`（独立 head 37px），其余
            四张 KPI 卡用 Statistic 内联标题（无 head）⇒ 同排卡的结构差 36px，
            标题基线不齐（实弹：首卡 head 高 37、其余 body 高 179 vs 首卡 143）。
            ⇒ 统一为 Statistic 内联标题，五张卡结构一致。 */}
        <Col xs={24} md={4}>
          <Card size="small" style={{ height: '100%', ...KPI_ROOT }} styles={KPI_BODY}>
            {/* 标题与另外四张 KPI 卡对齐：用与 antd Statistic 标题同度量的一行
                （13px / 次级色 / 下边距 4px）。**不复用 .ant-statistic-title 私有类名**
                ——那是 antd 内部实现，升级即漂移；自有类名在样式层显式定义同一度量。 */}
            <div className="bq-kpi-title">快速发起</div>
            <Button type="primary" icon={<AlertOutlined />} onClick={() => openWelcome()} block>
              对话
            </Button>
            <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginTop: 'auto', paddingTop: 6 }}>
              描述现象即可
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={4}>
          <Card
            size="small"
            hoverable
            onClick={() => navigate('approvals')}
            style={{ height: '100%', ...KPI_ROOT, ...(data.approvals_pending > 0 ? { borderColor: '#d48806' } : {}) }}
            styles={KPI_BODY}
          >
            <Statistic
              title="待审批"
              value={data.approvals_pending}
              valueStyle={data.approvals_pending > 0 ? { color: '#d48806' } : undefined}
              prefix={data.approvals_pending > 0 ? <ExclamationCircleFilled /> : undefined}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12, marginTop: 'auto' }}>
              {data.approvals_pending > 0 ? '点击进入审批中心' : '无挂起审批单'}
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={5}>
          <Card size="small" hoverable onClick={() => navigate('sessions')} style={{ height: '100%', ...KPI_ROOT }} styles={KPI_BODY}>
            <Statistic
              title="会话动态"
              value={ses.today}
              suffix={<Typography.Text type="secondary" style={{ fontSize: 12 }}>今日</Typography.Text>}
            />
            <Sparkline points={data.trend.map((t) => t.sessions)} />
            <Typography.Text type="secondary" style={{ fontSize: 12, marginTop: 'auto' }}>
              {days} 日成功率 {successRateLabel}
              {sesExt && sesExt.completed > 0 && <DeltaBadge cur={sesExt.success_rate} prev={sesExt.success_rate_prev} />}
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
              进行中 {ses.active} · 累计 {ses.total}，点击查看
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={4}>
          <Card size="small" style={{ height: '100%', ...KPI_ROOT }} styles={KPI_BODY}>
            <Statistic
              title="LLM 时延"
              value={latency && latency.samples > 0 ? latency.p50_ms : '—'}
              suffix={latency && latency.samples > 0 ? <Typography.Text type="secondary" style={{ fontSize: 12 }}>ms p50</Typography.Text> : undefined}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12, marginTop: 'auto' }}>
              {latency && latency.samples > 0 ? `p95 ${latency.p95_ms} ms · ${latency.samples} 样本` : '窗口内无 LLM 调用'}
            </Typography.Text>
          </Card>
        </Col>
        <Col xs={12} md={7}>
          <Card size="small" style={{ height: '100%', ...KPI_ROOT }} styles={KPI_BODY}>
            <Statistic
              title={`${days} 日成本`}
              value={fmtCost(u.cost_usd)}
              suffix={uExt && <DeltaBadge cur={u.cost_usd} prev={uExt.cost_usd_prev} betterWhen="down" />}
            />
            <Sparkline points={data.trend.map((t) => t.cost_usd)} color="#d48806" />
            <Typography.Text type="secondary" style={{ fontSize: 12, marginTop: 'auto' }}>
              今日 {fmtCost(todayCost)} · 日均 {fmtCost(u.cost_usd / days)} · {u.sessions_7d} 会话 ·{' '}
              {(u.prompt_tokens + u.completion_tokens).toLocaleString()} tokens
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
              诊断负荷 {fmtDurMin(uExt?.duration_min ?? 0)}（终态会话时长合计）
            </Typography.Text>
          </Card>
        </Col>
      </Row>

      <Row gutter={[12, 12]} align="stretch" style={{ marginTop: 12 }}>
        <Col xs={24} md={14}>
          <Card
            size="small"
            title="最近会话"
            extra={<Typography.Link onClick={() => navigate('sessions')}>全部</Typography.Link>}
            // 撑满行高：会话少时卡体不再半截（下方露白——目视复核在案）
            style={{ height: '100%' }}
          >
            <List
              size="small"
              dataSource={sessions.slice(0, 8)}
              // 空态紧凑化（批次四百六十九）：此前是一行纯文字，处在与「7 日趋势」
              // 等高的卡里 ⇒ 空会话时卡内 160px 留白（实弹），且没告诉用户能做什么。
              // ⇒ 换成带引导的空态（紧凑插画 + 明确动作指引）。
              locale={{
                emptyText: (
                  <div className="bq-table-empty">
                    <BianqueEmpty size="compact" />
                    <Typography.Text type="secondary">
                      暂无会话——点上方「对话」发起第一次提问，或点「全部」查看历史
                    </Typography.Text>
                  </div>
                ),
              }}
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
            style={{ height: '100%' }}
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

      {/* 洞察面三卡（全角色，属主口径；nil=取数失败整卡隐藏）
          布局改为 flex 自适应（批次四百六十九）：此前是 antd Row/Col 固定跨度
          （7+9+8+8+8 = 40 > 24）⇒ 末行只有 2 张卡占 16/24，**右侧 1/3 空置**
          （实弹：末行 560px / 容器 840px）。且卡片数随取数结果变化（2~5 张），
          固定跨度无法保证每行都满。
          ⇒ flex + flex-wrap：末行卡片用 flex-grow 自动撑满整行（无空隙），
             卡片数变化时排布自适应。 */}
      <div className="bq-insight-grid">
        {failures && <FailureAttributionCard failures={failures} onOpenSessions={() => navigate('sessions')} />}
        <ActivityFeed items={activity} connected={activityConnected} onOpen={openSession} />
        {quality && <QualityCard quality={quality} />}
        {followups && <FollowupCard followups={followups} />}
        {route && <RouteObserveCard route={route} />}
      </div>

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

      {isAdmin && alerts && <AlertsCard alerts={alerts} days={days} onOpenSession={openSession} />}

      {isAdmin && data.brain && <RegionLoadCard brain={data.brain} />}

      {isAdmin && <AssetHealthCard assets={a} degradedFaces={a.degraded ?? []} onOpenAsset={(v, t) => navigate(v, undefined, t)} />}

      {/* 被诊断资源图谱（批次四百四十八）：机器/集群大盘 + 「谁诊断过它」——
          admin 视角（非 admin 的资源图谱按本人会话口径，留在会话列表侧更合适）。 */}
      {isAdmin && <ResourceGraphCard days={days} />}

      {isAdmin && (
        <AuditCollapse
          items={data.recent_audit}
          activeKey={auditOpen}
          onChange={(keys) => {
            const arr = Array.isArray(keys) ? keys : [keys];
            setAuditOpen(arr as string[]);
            lsSetString('bq.overview.auditOpen', arr.length > 0 ? '1' : '0');
          }}
        />
      )}
    </div>
  );
}
