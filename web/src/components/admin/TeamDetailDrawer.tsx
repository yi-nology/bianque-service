// 团队详情抽屉（批次二百四十八追加三，从四格计数升级为联动资产实列表）：
// 人设/成员角色 + 四 Tab 资产列表（会话可点击跳时间线，知识/凭证/自动化给「共 N 条 +
// 去 X 页管理」的直达口径）。资产走既有列表端点客户端过滤——可见性服务端已收口，
// 非特权身份拿到的就是自己那份，列表与计数同真。
import { Drawer, Descriptions, Empty, Space, Spin, Statistic, Tabs, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type { TeamView } from '../../api/teams';
import { listSessions } from '../../api/sessions';
import { listCredentials } from '../../api/credentials';
import { listKnowledgeDocs } from '../../api/knowledge';
import { listAutomations } from '../../api/automations';
import type { SessionSummaryView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { SessionStatusTag } from '../shared/StatusTag';
import { fmtDateTime } from '../../utils/datetime';

interface TeamAssets {
  sessions?: SessionSummaryView[];
  credentials?: { name: string; type: string; enabled: boolean }[];
  docs?: { title: string; path: string }[];
  automations?: { title: string; enabled: boolean; trigger_type: string }[];
}

const LIST_N = 8; // 每类资产抽屉内最多平铺条数（超出看「共 N 条」口径）

export function TeamDetailDrawer({ team, open, onClose }: { team: TeamView | null; open: boolean; onClose: () => void }) {
  const [assets, setAssets] = useState<TeamAssets | null>(null);
  const [loading, setLoading] = useState(false);
  const openSession = useAssetNav((s) => s.openSession);

  useEffect(() => {
    if (!open || !team) return;
    setLoading(true);
    setAssets(null);
    const slug = team.slug;
    const fail = (k: keyof TeamAssets) => setAssets((s) => ({ ...(s ?? {}), [k]: [] }));
    void listSessions(slug)
      .then((r) => setAssets((s) => ({ ...(s ?? {}), sessions: r.sessions ?? [] })))
      .catch(() => fail('sessions'));
    void listCredentials()
      .then((r) =>
        setAssets((s) => ({
          ...(s ?? {}),
          credentials: (r.credentials ?? [])
            .filter((c) => c.scope === 'team' && c.team_id === slug)
            .map((c) => ({ name: c.name, type: c.type, enabled: c.enabled })),
        })),
      )
      .catch(() => fail('credentials'));
    // 团队档文档走**服务端团队过滤**（批次四百四十九）：全量下载 5998 篇再本地筛
    // 实测 5.5s/1.4MB ⇒ 抽屉打不开。
    void listKnowledgeDocs(0, 0, '', slug)
      .then((r) =>
        setAssets((s) => ({
          ...(s ?? {}),
          docs: (r.docs ?? []).map((d) => ({ title: d.title || d.name, path: d.path })),
        })),
      )
      .catch(() => fail('docs'));
    void listAutomations()
      .then((r) =>
        setAssets((s) => ({
          ...(s ?? {}),
          automations: (r.automations ?? [])
            .filter((a) => a.team_id === slug)
            .map((a) => ({ title: a.title, enabled: a.enabled, trigger_type: a.trigger_type })),
        })),
      )
      .catch(() => fail('automations'))
      .finally(() => setLoading(false));
  }, [open, team]);

  const owners = new Set(team?.owners ?? (team?.created_by ? [team.created_by] : []));
  const roles = new Map((team?.member_rows ?? []).map((r) => [r.username, r.role]));
  const all = [...new Set([...owners, ...(team?.members ?? [])])];
  const roleOf = (m: string) => (owners.has(m) ? 'owner' : roles.get(m) ?? 'member');

  const sessions = assets?.sessions ?? [];
  const credentials = assets?.credentials ?? [];
  const docs = assets?.docs ?? [];
  const automations = assets?.automations ?? [];

  const goSettings = (tab: string) => {
    onClose();
    window.location.hash = `#/settings?tab=${tab}`;
  };

  return (
    <Drawer title={`团队详情（${team?.slug ?? ''}）`} width="min(620px, 94vw)" open={open} onClose={onClose} destroyOnClose>
      {!team ? null : (
        <>
          <Descriptions size="small" column={1} bordered>
            <Descriptions.Item label="名称">{team.name || team.slug}</Descriptions.Item>
            <Descriptions.Item label="创建者 / 时间">
              {team.created_by} · {team.created_at ? fmtDateTime(team.created_at) : '—'}
            </Descriptions.Item>
            <Descriptions.Item label="团队人设">
              {team.instruction ? (
                <Typography.Paragraph style={{ whiteSpace: 'pre-wrap', marginBottom: 0, fontSize: 12 }}>
                  {team.instruction}
                </Typography.Paragraph>
              ) : (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  未设置（点列表「设置」填写，注入本队每个会话每个环节）
                </Typography.Text>
              )}
            </Descriptions.Item>
            <Descriptions.Item label="成员与角色">
              <Space wrap size={4}>
                {all.length === 0 && (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    暂无成员，关闭抽屉后点行内「+ 成员」拉人
                  </Typography.Text>
                )}
                {all.map((m) => {
                  const r = roleOf(m);
                  return (
                    <Tag key={m} color={r === 'owner' ? 'gold' : r === 'admin' ? 'blue' : undefined}>
                      {r === 'owner' ? `★ ${m}` : r === 'admin' ? `◆ ${m}` : m}
                    </Tag>
                  );
                })}
              </Space>
            </Descriptions.Item>
          </Descriptions>

          <Typography.Title level={5} style={{ marginTop: 16, marginBottom: 4 }}>
            挂团资产（联动面）
          </Typography.Title>
          <Spin spinning={loading}>
            <Tabs
              size="small"
              items={[
                {
                  key: 'sessions',
                  label: `会话 ${sessions.length > 0 ? `(${sessions.length})` : ''}`,
                  children: (
                    <AssetList
                      empty="还没有挂团会话——会话头部「+ 团队」挂团后本队共享只读"
                      total={sessions.length}
                      rows={sessions.slice(0, LIST_N).map((s) => ({
                        key: s.session_id,
                        primary: s.title || s.case_id,
                        tag: <SessionStatusTag status={s.status} />,
                        extra: s.updated_at ? fmtDateTime(s.updated_at) : '',
                        onClick: () => {
                          onClose();
                          openSession(s.session_id);
                        },
                      }))}
                    />
                  ),
                },
                {
                  key: 'docs',
                  label: `知识文档 ${docs.length > 0 ? `(${docs.length})` : ''}`,
                  children: (
                    <AssetList
                      empty="没有团队档知识文档——知识页建档时作用域选本队，仅本队会话可召回"
                      total={docs.length}
                      onMore={() => goSettings('knowledge')}
                      moreLabel="去知识页管理"
                      rows={docs.slice(0, LIST_N).map((d) => ({
                        key: d.path,
                        primary: d.title,
                        extra: d.path,
                      }))}
                    />
                  ),
                },
                {
                  key: 'creds',
                  label: `凭证 ${credentials.length > 0 ? `(${credentials.length})` : ''}`,
                  children: (
                    <AssetList
                      empty="没有团队档凭证——凭证建档作用域选本队，本队成员可见可用"
                      total={credentials.length}
                      onMore={() => goSettings('credentials')}
                      moreLabel="去凭证页管理"
                      rows={credentials.slice(0, LIST_N).map((c) => ({
                        key: c.name,
                        primary: c.name,
                        tag: <Tag color={c.enabled ? 'green' : 'default'}>{c.enabled ? '启用' : '停用'}</Tag>,
                        extra: c.type,
                      }))}
                    />
                  ),
                },
                {
                  key: 'autos',
                  label: `自动化 ${automations.length > 0 ? `(${automations.length})` : ''}`,
                  children: (
                    <AssetList
                      empty="没有挂团自动化——定时任务表单选本队，到点产出自动落团"
                      total={automations.length}
                      onMore={() => {
                        onClose();
                        window.location.hash = '#/workflows';
                      }}
                      moreLabel="去工作流页管理"
                      rows={automations.slice(0, LIST_N).map((a) => ({
                        key: a.title,
                        primary: a.title,
                        tag: <Tag color={a.enabled ? 'green' : 'default'}>{a.enabled ? '启用' : '停用'}</Tag>,
                        extra: a.trigger_type,
                      }))}
                    />
                  ),
                },
              ]}
            />
          </Spin>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, 1fr)', gap: 8, marginTop: 8 }}>
            <Statistic title="会话" value={sessions.length} />
            <Statistic title="凭证" value={credentials.length} />
            <Statistic title="知识文档" value={docs.length} />
            <Statistic title="自动化" value={automations.length} />
          </div>
          <Typography.Paragraph type="secondary" style={{ fontSize: 11, marginTop: 12, marginBottom: 0 }}>
            联动入口：会话头部「+ 团队」挂团共享；凭证/知识库建档选团队档；定时任务与事件源表单选团队；
            总览用量报表按团队切片；告警路由与 webhook 产出自动落团。
          </Typography.Paragraph>
        </>
      )}
    </Drawer>
  );
}

// AssetList 资产平铺列表（primary+tag+extra 行；empty 引导；onMore=去对应页管理）。
function AssetList({
  rows,
  empty,
  total,
  moreLabel,
  onMore,
}: {
  rows: { key: string; primary: string; tag?: React.ReactNode; extra?: string; onClick?: () => void }[];
  empty: string;
  total: number;
  moreLabel?: string;
  onMore?: () => void;
}) {
  if (rows.length === 0) {
    return (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={<Typography.Text type="secondary" style={{ fontSize: 12 }}>{empty}</Typography.Text>}
        style={{ margin: '16px 0' }}
      />
    );
  }
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
      {rows.map((r) => (
        <div
          key={r.key}
          onClick={r.onClick}
          style={{
            display: 'flex', alignItems: 'center', gap: 8, fontSize: 12,
            padding: '4px 8px', borderRadius: 6, cursor: r.onClick ? 'pointer' : 'default',
            background: 'var(--bg-hover, rgba(0,0,0,0.02))',
          }}
        >
          {r.tag}
          <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontWeight: 500 }}>
            {r.onClick ? <a>{r.primary}</a> : r.primary}
          </span>
          {r.extra && (
            <Typography.Text type="secondary" style={{ fontSize: 11, whiteSpace: 'nowrap' }}>
              {r.extra}
            </Typography.Text>
          )}
        </div>
      ))}
      {total > rows.length && (
        <Typography.Text type="secondary" style={{ fontSize: 11, paddingLeft: 8 }}>
          共 {total} 条，仅展示前 {rows.length} 条
          {onMore && moreLabel && (
            <>
              ，<Typography.Link style={{ fontSize: 11 }} onClick={onMore}>{moreLabel}</Typography.Link>
            </>
          )}
        </Typography.Text>
      )}
    </div>
  );
}
