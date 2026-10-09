// 团队详情抽屉（批次二百四十八「团队信息+联动」面）：人设/成员角色/挂团资产四格。
// 资产计数走既有列表端点客户端过滤（admin 全量、成员本队可见——可见性服务端已收口，
// 非特权身份拿到的就是自己那份，计数同真）。
import { Drawer, Descriptions, Space, Tag, Typography, Spin, Statistic } from 'antd';
import { useEffect, useState } from 'react';
import type { TeamView } from '../../api/teams';
import { listSessions } from '../../api/sessions';
import { listCredentials } from '../../api/credentials';
import { listKnowledgeDocs } from '../../api/knowledge';
import { listAutomations } from '../../api/automations';
import { fmtDateTime } from '../../utils/datetime';

interface LinkStats {
  sessions?: number | null;
  credentials?: number | null;
  docs?: number | null;
  automations?: number | null;
}

export function TeamDetailDrawer({ team, open, onClose }: { team: TeamView | null; open: boolean; onClose: () => void }) {
  const [stats, setStats] = useState<LinkStats | null>(null);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (!open || !team) return;
    setLoading(true);
    setStats(null);
    // 四路并行计数（失败一路置 null=该格「—」，不拖垮整卡）
    const slug = team.slug;
    void listSessions(slug)
      .then((r) => setStats((s) => ({ ...s, sessions: r.sessions?.length ?? 0 })))
      .catch(() => setStats((s) => ({ ...s, sessions: null })));
    void listCredentials()
      .then((r) => setStats((s) => ({ ...s, credentials: (r.credentials ?? []).filter((c) => c.scope === 'team' && c.team_id === slug).length })))
      .catch(() => setStats((s) => ({ ...s, credentials: null })));
    void listKnowledgeDocs()
      .then((r) => setStats((s) => ({ ...s, docs: (r.docs ?? []).filter((d) => d.team_slug === slug).length })))
      .catch(() => setStats((s) => ({ ...s, docs: null })));
    void listAutomations()
      .then((r) => setStats((s) => ({ ...s, automations: (r.automations ?? []).filter((a) => a.team_id === slug).length })))
      .catch(() => setStats((s) => ({ ...s, automations: null })))
      .finally(() => setLoading(false));
  }, [open, team]);

  const owners = new Set(team?.owners ?? team?.created_by ? [team!.created_by] : []);
  const roles = new Map((team?.member_rows ?? []).map((r) => [r.username, r.role]));
  const members = team?.members ?? [];
  const roleOf = (m: string) => (owners.has(m) ? 'owner' : roles.get(m) ?? 'member');
  // 成员展示=owner ∪ 成员行并集（建团者不入成员表——此前成员列空白被用户读成「空洞」）
  const all = [...new Set([...owners, ...members])];

  return (
    <Drawer title={`团队详情（${team?.slug ?? ''}）`} width="min(560px, 92vw)" open={open} onClose={onClose} destroyOnClose>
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
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>未设置（点列表「设置」填写，注入本队每个会话）</Typography.Text>
              )}
            </Descriptions.Item>
            <Descriptions.Item label="成员与角色">
              <Space wrap size={4}>
                {all.length === 0 && <Typography.Text type="secondary" style={{ fontSize: 12 }}>暂无成员，点列表行「+ 成员」拉人</Typography.Text>}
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
          <Typography.Title level={5} style={{ marginTop: 16, marginBottom: 8 }}>挂团资产（联动面）</Typography.Title>
          <Spin spinning={loading}>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, 1fr)', gap: 8 }}>
              <Statistic title="会话（挂团）" value={stats?.sessions ?? '—'} />
              <Statistic title="团队档凭证" value={stats?.credentials ?? '—'} />
              <Statistic title="团队知识文档" value={stats?.docs ?? '—'} />
              <Statistic title="挂团自动化" value={stats?.automations ?? '—'} />
            </div>
          </Spin>
          <Typography.Paragraph type="secondary" style={{ fontSize: 11, marginTop: 12, marginBottom: 0 }}>
            联动入口：会话头部「+ 团队」挂团共享；凭证/知识库建档选团队档；定时任务与事件源表单选团队；
            总览用量报表按团队切片。告警路由与 webhook 产出自动落团。
          </Typography.Paragraph>
        </>
      )}
    </Drawer>
  );
}
