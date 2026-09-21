// 插件总览页（插件化可视化）：以「领域包=插件」为中心的组成聚合视图——
// 装了什么、由什么组成、依赖是否满足。只读；装/卸插件 = experts/ 目录放/删包 + 重载。
import { App as AntApp, Alert, Button, Card, Drawer, Empty, Input, Space, Spin, Tag, Typography } from 'antd';
import { ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { useMemo, useState } from 'react';
import * as pluginsApi from '../../api/plugins';
import { reloadExperts } from '../../api/experts';
import { useAssetNav } from '../../store/assetNavStore';
import type { PluginView } from '../../types/api';
import { errMsg } from '../../api/client';
import { useListResource } from '../../hooks/useListResource';

export function PluginsView() {
  const { message, modal } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const [detail, setDetail] = useState<PluginView | null>(null);

  const { rows, loading, refetch: fetchList } = useListResource<PluginView>(
    async () => (await pluginsApi.listPlugins()).plugins,
    '插件清单加载失败',
  );

  const doReload = () => {
    modal.confirm({
      title: '重载全部领域包？',
      content: '重扫 experts/ 目录 → 全量校验 → 原子热替换；校验失败旧视图继续服务。凭证 pack 类型与前提警告一并刷新。',
      okText: '重载',
      cancelText: '取消',
      onOk: () =>
        void reloadExperts()
          .then(() => {
            message.success('重载完成');
            fetchList();
          })
          .catch((e) => message.error(errMsg(e, '重载失败'))),
    });
  };

  // 页内搜索 + 「需要关注/就绪」分组（批次三十七，对标 ZCode PluginStore 的分区浏览与
  // 搜索让位形态）：搜索命中 名称/描述/专家/技能；有前提缺失的包单独成组置顶。
  const [query, setQuery] = useState('');
  const { attention, ready, searching, noHit } = useMemo(() => {
    const q = query.trim().toLowerCase();
    const searchingNow = q !== '';
    const words = q ? q.split(/\s+/) : [];
    const hit = rows.filter((p) => {
      if (!words.length) return true;
      const hay = [p.name, p.dir, p.description ?? '', ...p.experts, ...p.skills].join(' ').toLowerCase();
      return words.every((w) => hay.includes(w));
    });
    return {
      attention: hit.filter((p) => p.requires_credentials.some((r) => !r.satisfied)),
      ready: hit.filter((p) => !p.requires_credentials.some((r) => !r.satisfied)),
      searching: searchingNow,
      noHit: searchingNow && hit.length === 0,
    };
  }, [rows, query]);

  const totals = rows.reduce(
    (acc, p) => ({
      experts: acc.experts + p.experts.length,
      skills: acc.skills + p.skills.length,
      mcp: acc.mcp + p.mcp_manifests.length,
      credTypes: acc.credTypes + p.credential_types.length,
    }),
    { experts: 0, skills: 0, mcp: 0, credTypes: 0 },
  );

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          message="插件 = experts/ 下的领域包（专家+技能+MCP 契约+凭证类型的可分发组合）。本页只读展示组成与依赖满足态；安装/卸载 = 目录放包/删包后点「重载」。"
        />
        <Space>
          <Button icon={<ReloadOutlined />} onClick={doReload}>
            重载插件
          </Button>
          <Typography.Text type="secondary">
            {rows.length} 个插件 · {totals.experts} 专家 · {totals.skills} 技能 · {totals.mcp} MCP 契约 ·{' '}
            {totals.credTypes} 凭证类型
          </Typography.Text>
        </Space>
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
          placeholder="搜索插件：名称 / 描述 / 专家 / 技能"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ maxWidth: 420 }}
        />
        <Spin spinning={loading}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(380px, 1fr))', gap: 8 }}>
            {!searching && attention.length > 0 && (
              <div style={{ gridColumn: '1 / -1' }}>
                <Typography.Text type="warning" strong style={{ fontSize: 12 }}>
                  需要关注（{attention.length} 个包有未满足前提）
                </Typography.Text>
              </div>
            )}
            {(searching ? [...attention, ...ready] : rows).map((p) => {
              const unmet = p.requires_credentials.filter((r) => !r.satisfied);
              return (
                <Card
                  key={p.dir}
                  size="small"
                  hoverable
                  onClick={() => setDetail(p)}
                  title={
                    <Space size={6}>
                      <b>{p.name}</b>
                      {p.version && <Tag>v{p.version}</Tag>}
                      <Tag color="geekblue">契约 v{p.api_version}</Tag>
                      {unmet.length > 0 && <Tag color="red">{unmet.length} 项前提缺失</Tag>}
                    </Space>
                  }
                >
                  <Space direction="vertical" size={4} style={{ width: '100%' }}>
                    {p.description && (
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {p.description}
                      </Typography.Text>
                    )}
                    <Space size={4} wrap>
                      <Tag color="blue">专家 {p.experts.length}</Tag>
                      <Tag color="cyan">技能 {p.skills.length}</Tag>
                      <Tag color="purple">MCP 契约 {p.mcp_manifests.length}</Tag>
                      <Tag color="magenta">凭证类型 {p.credential_types.length}</Tag>
                    </Space>
                    <Space size={4} wrap>
                      {p.requires_credentials.map((r) => (
                        <Tag key={r.type} color={r.satisfied ? 'green' : 'red'}>
                          {r.satisfied ? '✓' : '✗'} 凭证 {r.type}
                        </Tag>
                      ))}
                      {p.depends_mcp.map((d) => (
                        <Tag key={d.name} color="orange">
                          MCP {d.name}
                          {d.min_version ? ` ≥${d.min_version}` : ''}
                        </Tag>
                      ))}
                    </Space>
                  </Space>
                </Card>
              );
            })}
            {!searching && attention.length > 0 && ready.length > 0 && (
              <div style={{ gridColumn: '1 / -1' }}>
                <Typography.Text type="secondary" strong style={{ fontSize: 12 }}>
                  就绪（{ready.length}）
                </Typography.Text>
              </div>
            )}
            {noHit && !loading && (
              <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 48 }}>
                <Empty description={`没有匹配「${query.trim()}」的插件`} />
              </div>
            )}
            {rows.length === 0 && !loading && (
              <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 48 }}>
                <Empty description="暂无插件——把领域包放进 experts/ 目录后重载" />
              </div>
            )}
          </div>
        </Spin>
      </Space>

      <Drawer
        title={
          detail && (
            <Space size={6}>
              <b>{detail.name}</b>
              {detail.version && <Tag>v{detail.version}</Tag>}
              <Tag color="geekblue">契约 v{detail.api_version}</Tag>
            </Space>
          )
        }
        open={detail !== null}
        onClose={() => setDetail(null)}
        width={480}
      >
        {detail && (
          <Space direction="vertical" size={12} style={{ width: '100%' }}>
            {detail.description && <Typography.Paragraph type="secondary">{detail.description}</Typography.Paragraph>}
            <Section title="装配图">
              <AssemblyGraph p={detail} />
            </Section>
            <Section title={`专家（${detail.experts.length}）`}>
              {detail.experts.map((slug) => (
                <Tag key={slug} color="blue" style={{ cursor: 'pointer' }} onClick={() => navigate('experts', slug)}>
                  {slug}
                </Tag>
              ))}
            </Section>
            <Section title={`技能（${detail.skills.length}）`}>
              {detail.skills.map((n) => (
                <Tag key={n} color="cyan" style={{ cursor: 'pointer' }} onClick={() => navigate('skills', n)}>
                  {n}
                </Tag>
              ))}
            </Section>
            <Section title={`MCP 契约（${detail.mcp_manifests.length}）`}>
              {detail.mcp_manifests.map((s) => (
                <Tag key={s} color="purple" style={{ cursor: 'pointer' }} onClick={() => navigate('mcp', s)}>
                  {s}
                </Tag>
              ))}
            </Section>
            <Section title={`凭证类型（${detail.credential_types.length}）`}>
              {detail.credential_types.map((n) => (
                <Tag key={n} color="magenta" style={{ cursor: 'pointer' }} onClick={() => navigate('credentials')}>
                  {n}
                </Tag>
              ))}
            </Section>
            {(detail.depends_skills.length > 0 || detail.depends_mcp.length > 0) && (
              <Section title="环境依赖">
                {detail.depends_skills.map((n) => (
                  <Tag key={n}>技能 {n}</Tag>
                ))}
                {detail.depends_mcp.map((d) => (
                  <Tag key={d.name} color="orange">
                    MCP {d.name}
                    {d.min_version ? ` ≥${d.min_version}` : ''}
                  </Tag>
                ))}
              </Section>
            )}
            {(detail.provides_skills.length > 0 || detail.provides_experts.length > 0) && (
              <Section title="能力产出">
                {detail.provides_skills.map((n) => (
                  <Tag key={n} color="green">
                    技能 {n}
                  </Tag>
                ))}
                {detail.provides_experts.map((n) => (
                  <Tag key={n} color="green">
                    专家 {n}
                  </Tag>
                ))}
              </Section>
            )}
            {detail.changelog && (
              <Section title="变更记录">
                <Typography.Text code>{detail.dir}/{detail.changelog}</Typography.Text>
              </Section>
            )}
          </Space>
        )}
      </Drawer>
    </div>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div>
      <Typography.Text strong style={{ display: 'block', marginBottom: 4 }}>
        {title}
      </Typography.Text>
      <Space size={4} wrap>
        {children}
      </Space>
    </div>
  );
}

// ── 装配图（分层 SVG，零依赖）：插件包 → 组成四类 → 外部依赖（凭证前提/MCP 依赖按满足态着色）──

const CAT_NODES: Array<{ key: 'experts' | 'skills' | 'mcp_manifests' | 'credential_types'; label: string; color: string }> = [
  { key: 'experts', label: '专家', color: '#1677ff' },
  { key: 'skills', label: '技能', color: '#13c2c2' },
  { key: 'mcp_manifests', label: 'MCP 契约', color: '#722ed1' },
  { key: 'credential_types', label: '凭证类型', color: '#eb2f96' },
];

function AssemblyGraph({ p }: { p: PluginView }) {
  const W = 440;
  const rootY = 26;
  const catY = 108;
  const extY = 214;
  const externals: Array<{ label: string; ok: boolean }> = [
    ...p.requires_credentials.map((r) => ({ label: `凭证 ${r.type}`, ok: r.satisfied })),
    ...p.depends_mcp.map((d) => ({ label: `MCP ${d.name}${d.min_version ? ` ≥${d.min_version}` : ''}`, ok: true })),
  ];
  const slotW = W / 4;
  const catCenters = CAT_NODES.map((_, i) => slotW * i + slotW / 2);
  const extSlots = externals.length === 0 ? [] : externals.map((_, i) => (W / externals.length) * i + W / externals.length / 2);
  return (
    <svg width="100%" viewBox={`0 0 ${W} ${externals.length > 0 ? 268 : 170}`} role="img" aria-label={`${p.name} 装配图`}>
      {/* root → 分类边 */}
      {catCenters.map((cx, i) => (
        <line key={i} x1={W / 2} y1={rootY + 22} x2={cx} y2={catY} stroke="#d9d9d9" strokeWidth={1.2} />
      ))}
      {/* 分类 → 外部依赖边（红=前提缺失） */}
      {externals.map((e, i) => (
        <line
          key={`e${i}`}
          x1={W / 2}
          y1={catY + 22}
          x2={extSlots[i]}
          y2={extY}
          stroke={e.ok ? '#b7eb8f' : '#ffa39e'}
          strokeWidth={1.4}
          strokeDasharray={e.ok ? undefined : '4 3'}
        />
      ))}
      {/* root 节点 */}
      <g>
        <rect x={W / 2 - 70} y={rootY} width={140} height={30} rx={6} fill="#1677ff" />
        <text x={W / 2} y={rootY + 20} textAnchor="middle" fill="#fff" fontSize={13} fontWeight={600}>
          {p.name}{p.version ? ` v${p.version}` : ''}
        </text>
      </g>
      {/* 分类节点 */}
      {CAT_NODES.map((c, i) => {
        const count = p[c.key].length;
        return (
          <g key={c.key}>
            <rect x={catCenters[i] - 46} y={catY} width={92} height={26} rx={5} fill="#fff" stroke={c.color} strokeWidth={1.2} />
            <text x={catCenters[i]} y={catY + 17} textAnchor="middle" fill={count > 0 ? c.color : '#bfbfbf'} fontSize={12}>
              {c.label} {count}
            </text>
          </g>
        );
      })}
      {/* 外部依赖节点 */}
      {externals.map((e, i) => (
        <g key={`x${i}`}>
          <rect x={extSlots[i] - 62} y={extY} width={124} height={26} rx={5} fill="#fff" stroke={e.ok ? '#95de64' : '#ff7875'} strokeWidth={1.2} strokeDasharray={e.ok ? undefined : '4 3'} />
          <text x={extSlots[i]} y={extY + 17} textAnchor="middle" fill={e.ok ? '#389e0d' : '#cf1322'} fontSize={11}>
            {e.label}{e.ok ? '' : '（缺失）'}
          </text>
        </g>
      ))}
    </svg>
  );
}
