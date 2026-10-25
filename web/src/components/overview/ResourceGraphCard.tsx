// 被诊断资源图谱卡（批次四百四十八）：机器/集群大盘 + 「谁诊断过它」。
//
// # 为什么要有这张卡
//
// 平台**没有**主机/集群清单（资源由每次诊断经 MCP 即时发现，落在会话的 host/cluster
// 列上）⇒ 运维问「这台机器上发生过什么、谁诊断过它、最近一次是什么时候」时，终端里
// 只能逐条会话翻。⇒ 这张卡把诊断行为聚成**图**：左列=被诊断资源（机器/集群），
// 右列=用���它们的专家，节点带**大盘信息**（诊断会话数/失败数/最近一次）。
//
// # 与既有面的关系
//
//   - **装配血缘**（技能/专家卡上的「血缘」）：「这个专家会什么」=静态装配面；
//   - 本卡：「这个专家在哪些机器上用过」=动态使用面。两者正交。
//
// ⚠️ **口径诚实**：① 无数据时不画空图（显「暂无被诊断资源」——「平台还没诊断过任何
// 机器」与「图挂了」必须可区分）；② 失败数>0 的资源节点标 warn（不是 down：down 在
// 本仓语义里=节点不可用，而「有失败」≠「机器坏了」）。
import { useEffect, useMemo, useState } from 'react';
import { Card, Empty, Space, Spin, Statistic, Tag, Typography } from 'antd';
import { errMsg } from '../../api/client';
import { getResourceGraph } from '../../api/resourceGraph';
import type { ResourceGraphView } from '../../types/api';
import { TopologyChart } from '../charts/TopologyChart';
import type { ChartSpecVM } from '../../types/domain';

/** 图谱卡：被诊断资源（机器/集群）→ 用过它们的专家。 */
export function ResourceGraphCard({ days = 7 }: { days?: number }) {
  const [data, setData] = useState<ResourceGraphView | null>(null);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');

  useEffect(() => {
    let alive = true;
    setLoading(true);
    getResourceGraph(days)
      .then((d) => {
        if (!alive) return;
        setData(d);
        setErr('');
      })
      .catch((e) => {
        if (!alive) return;
        setErr(errMsg(e, '被诊断资源图谱加载失败'));
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [days]);

  // 资源节点（机器/集群）→ 专家节点 ⇒ 拓扑图（复用报告里的拓扑渲染：分组列排 +
  // hover 高亮邻接）。节点状态：有失败 ⇒ warn；否则 ok。
  const spec = useMemo<ChartSpecVM | null>(() => {
    if (!data || !data.nodes?.length) return null;
    const nodes = data.nodes.map((n) => ({
      id: n.id,
      label: n.label,
      status: (n.failed > 0 ? 'warn' : 'ok') as 'ok' | 'warn',
      group: n.kind === 'host' ? '机器' : n.kind === 'cluster' ? '集群' : '专家',
    }));
    const edges = (data.edges ?? [])
      .filter((e) => nodes.some((n) => n.id === e.from) && nodes.some((n) => n.id === e.to))
      .map((e) => ({ from: e.from, to: e.to, status: (e.failed > 0 ? 'warn' : 'ok') as 'ok' | 'warn' }));
    return { kind: 'topo', title: '被诊断资源 → 专家', nodes, edges };
  }, [data]);

  const resources = data?.resources ?? 0;
  const sessions = data?.sessions ?? 0;

  return (
    <Card
      size="small"
      title="被诊断资源"
      style={{ marginTop: 12 }}
      extra={
        <Space size={16}>
          <Statistic title="资源" value={resources} valueStyle={{ fontSize: 16 }} />
          <Statistic title="诊断组合" value={sessions} valueStyle={{ fontSize: 16 }} />
          <Tag>近 {data?.window_days ?? days} 天</Tag>
        </Space>
      }
    >
      {err ? (
        <Typography.Text type="secondary">{err}</Typography.Text>
      ) : loading ? (
        <Spin tip="正在汇总被诊断资源…">
          <div style={{ height: 80 }} />
        </Spin>
      ) : !spec ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无被诊断资源（平台还没诊断过机器/集群）" />
      ) : (
        <>
          <TopologyChart spec={spec as Extract<ChartSpecVM, { kind: 'topo' }>} />
          <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: 8, marginBottom: 0 }}>
            左列=被诊断过的机器/集群，右列=在这些资源上跑过的专家；黄色=该资源上有失败环节。
            {data?.truncated ? '（资源较多，仅展示 Top 若干）' : ''}
          </Typography.Paragraph>
        </>
      )}
    </Card>
  );
}
