// 插件市场（批次五十三续，对标 ZCode marketplace 页形态）：大标题+全宽搜索+已安装
// 图标行+分段 Tab（全部/已安装/市场）+分类卡片网格。管理动作（启停/升级/卸载/安装
// bundle）收敛进卡片与「…」菜单；点图标行/卡片标题开详情抽屉（装配图）。
import { App as AntApp, Avatar, Button, Card, Drawer, Dropdown, Empty, Input, Modal, Popconfirm, Segmented, Space, Spin, Switch, Tabs, Tag, Typography } from 'antd';
import { CloudDownloadOutlined, EllipsisOutlined, ReloadOutlined, SearchOutlined, UploadOutlined } from '@ant-design/icons';
import { useMemo, useState } from 'react';
import * as pluginsApi from '../../api/plugins';
import { reloadExperts } from '../../api/experts';
import { useAssetNav } from '../../store/assetNavStore';
import type { MarketEntryView, PluginAdminView, PluginView } from '../../types/api';
import { errMsg } from '../../api/client';
import { useListResource } from '../../hooks/useListResource';
import { SkillsView } from '../skills/SkillsView';
import { McpView } from '../mcp/McpView';

type MarketTab = 'all' | 'installed' | 'market';

// 色板：按包名哈希取色（图标瓦片底色，深色主题友好）。
const TILE_COLORS = ['#1677ff', '#13c2c2', '#722ed1', '#eb2f96', '#fa8c16', '#52c41a', '#2f54eb', '#faad14'];

function tileColor(name: string): string {
  let h = 0;
  for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) >>> 0;
  return TILE_COLORS[h % TILE_COLORS.length];
}

function Tile({ name, size = 44 }: { name: string; size?: number }) {
  const bg = tileColor(name);
  return (
    <div
      style={{
        width: size, height: size, borderRadius: 10, background: bg, color: '#fff',
        display: 'grid', placeItems: 'center', fontWeight: 700, fontSize: size * 0.42,
        flexShrink: 0, userSelect: 'none',
      }}
      aria-label={name}
    >
      {(name[0] ?? '?').toUpperCase()}
    </div>
  );
}

export function PluginsView() {
  const { message, modal } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const [detail, setDetail] = useState<PluginView | null>(null);
  const [tab, setTab] = useState<MarketTab>('all');
  const [hub, setHub] = useState<'plugins' | 'skills' | 'mcp'>('plugins');
  const [query, setQuery] = useState('');

  const { rows, loading, refetch: fetchList } = useListResource<PluginView>(
    async () => (await pluginsApi.listPlugins()).plugins,
    '插件清单加载失败',
  );
  const { rows: adminRows, loading: adminLoading, refetch: fetchAdmin } = useListResource<PluginAdminView>(
    async () => (await pluginsApi.listPluginAdmin()).plugins,
    '插件登记加载失败',
  );
  const [marketRows, setMarketRows] = useState<MarketEntryView[] | null>(null);
  const [marketLoading, setMarketLoading] = useState(false);
  const [installOpen, setInstallOpen] = useState(false);
  const [installPath, setInstallPath] = useState('');
  const [upgradeName, setUpgradeName] = useState<string | null>(null);

  const loadMarket = () => {
    setMarketLoading(true);
    pluginsApi
      .listMarket()
      .then((r) => setMarketRows(r.entries))
      .catch((e) => message.error(errMsg(e, '市场索引加载失败')))
      .finally(() => setMarketLoading(false));
  };
  const refetchAll = () => {
    fetchAdmin();
    fetchList();
    loadMarket();
  };

  const doInstall = (path: string, name: string | null) => {
    const op = name === null ? () => pluginsApi.installPlugin(path) : () => pluginsApi.upgradePlugin(name, path);
    return op()
      .then((r) => {
        message.success(`${name === null ? '安装' : '升级'}成功：${r.name}（已热生效）`);
        setInstallOpen(false);
        setInstallPath('');
        setUpgradeName(null);
        refetchAll();
      })
      .catch((e) => message.error(errMsg(e, `${name === null ? '安装' : '升级'}失败`)));
  };

  const doReload = () => {
    modal.confirm({
      title: '重载全部领域包？',
      content: '重扫 experts/ 目录 → 全量校验 → 原子热替换；校验失败旧视图继续服务。',
      okText: '重载',
      cancelText: '取消',
      onOk: () =>
        void reloadExperts()
          .then(() => {
            message.success('重载完成');
            refetchAll();
          })
          .catch((e) => message.error(errMsg(e, '重载失败'))),
    });
  };

  const doUninstall = (name: string) =>
    pluginsApi
      .uninstallPlugin(name)
      .then(() => {
        message.success(`已卸载 ${name}（目录在 experts/_trash 可手工找回）`);
        refetchAll();
      })
      .catch((e) => message.error(errMsg(e, '卸载失败')));

  const doToggle = (name: string, next: boolean) =>
    pluginsApi
      .setPluginEnabled(name, next)
      .then(() => {
        message.success(next ? `已启用 ${name}` : `已禁用 ${name}（整包跳过加载）`);
        refetchAll();
      })
      .catch((e) => message.error(errMsg(e, '启停失败')));

  // 组成详情按包名索引（卡片 meta 行与详情抽屉共用）。
  const composeByName = useMemo(() => {
    const m = new Map<string, PluginView>();
    for (const p of rows) m.set(p.name, p);
    return m;
  }, [rows]);

  const q = query.trim().toLowerCase();
  const hitInstalled = adminRows.filter((p) => {
    if (!q) return true;
    const comp = composeByName.get(p.name);
    const hay = [p.name, p.description ?? '', p.version ?? '', ...(comp?.experts ?? []), ...(comp?.skills ?? []), ...(comp?.chains ?? [])]
      .join(' ')
      .toLowerCase();
    return hay.includes(q);
  });
  const hitMarket = (marketRows ?? []).filter(
    (e) => !q || [e.name, e.id, e.category ?? ''].join(' ').toLowerCase().includes(q),
  );
  const visibleInstalled = tab === 'market' ? [] : hitInstalled;
  const visibleMarket = tab === 'installed' ? [] : hitMarket;

  return (
    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
      {/* 头部：扩展中心标题（插件市场/技能资产/MCP 服务三 Tab，常驻可切）+ 右侧动作 */}
      <div style={{ padding: '28px 44px 0', display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
        <div>
          <Typography.Title level={3} style={{ margin: 0 }}>
            插件市场
          </Typography.Title>
          <Typography.Text type="secondary">用插件为扁鹊扩展专家、技能与 MCP 能力；技能与 MCP 服务在此统一管理</Typography.Text>
        </div>
        <Space size={8}>
          <Button icon={<ReloadOutlined />} onClick={doReload} title="重载全部领域包" />
          <Button icon={<UploadOutlined />} onClick={() => { setInstallPath(''); setUpgradeName(null); setInstallOpen(true); }}>
            安装 bundle
          </Button>
        </Space>
      </div>
      <Tabs
        activeKey={hub}
        onChange={(k) => setHub(k as typeof hub)}
        items={[
          { key: 'plugins', label: '插件' },
          { key: 'skills', label: '技能资产' },
          { key: 'mcp', label: 'MCP 服务' },
        ]}
        style={{ marginBottom: 8 }}
      />
      <div style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}>
        {hub === 'skills' ? (
          <SkillsView />
        ) : hub === 'mcp' ? (
          <McpView />
        ) : (
        <div style={{ flex: 1, overflowY: 'auto', padding: '4px 44px 28px' }}>

      {/* 全宽搜索 */}
      <Input
        size="large"
        allowClear
        prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
        placeholder="搜索插件：名称 / 描述 / 专家 / 技能"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        style={{ maxWidth: 860, marginBottom: 20 }}
      />

      {/* 已安装图标行 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}>
        <Typography.Text strong>已安装（{adminRows.length}）</Typography.Text>
        <Segmented
          value={tab}
          onChange={(v) => setTab(v as MarketTab)}
          options={[{ label: '全部', value: 'all' }, { label: '已安装', value: 'installed' }, { label: '市场', value: 'market' }]}
        />
      </div>
      <Spin spinning={adminLoading}>
        <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', marginBottom: 26 }}>
          {visibleInstalled.map((p) => (
            <div
              key={p.name}
              onClick={() => {
                const comp = composeByName.get(p.name);
                if (comp) setDetail(comp);
                else message.info(`${p.name}：登记在册但目录漂移（ experts/ 无此包）`);
              }}
              style={{ cursor: 'pointer', textAlign: 'center', width: 64 }}
              title={`${p.name}${p.version ? ` v${p.version}` : ''}（${p.source}）`}
            >
              <div style={{ position: 'relative' }}>
                <Tile name={p.name} />
                {p.disabled && (
                  <span
                    style={{
                      position: 'absolute', right: -2, bottom: -2, width: 10, height: 10, borderRadius: 7,
                      background: '#faad14', border: '2px solid var(--bg-container, #1f1f1f)',
                    }}
                    title="已禁用"
                  />
                )}
              </div>
              <Typography.Text style={{ fontSize: 12, display: 'block', marginTop: 4, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {p.name}
              </Typography.Text>
            </div>
          ))}
          {visibleInstalled.length === 0 && !adminLoading && tab !== 'market' && (
            <Typography.Text type="secondary">无匹配的已安装插件</Typography.Text>
          )}
        </div>
      </Spin>

      {/* 已安装卡片网格 */}
      {tab !== 'market' && (
        <SectionTitle text={`已安装插件（${visibleInstalled.length}）`} />
      )}
      {tab !== 'market' && (
        <Spin spinning={loading || adminLoading}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(430px, 1fr))', gap: 12 }}>
            {visibleInstalled.map((p) => {
              const comp = composeByName.get(p.name);
              return (
                <Card key={p.name} size="small" styles={{ body: { padding: '14px 16px' } }}>
                  <div style={{ display: 'flex', gap: 12 }}>
                    <Tile name={p.name} />
                    <div style={{ flex: 1, minWidth: 0 }}>
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                        <Space size={6}>
                          <b>{p.name}</b>
                          <Tag color={p.source === 'core' ? 'gold' : 'purple'}>{p.source}</Tag>
                          {p.version && <Tag>v{p.version}</Tag>}
                          {p.origin && <Tag>{p.origin}</Tag>}
                          {p.disabled && <Tag color="warning">已禁用</Tag>}
                          {!p.dir_present && <Tag color="red">目录漂移</Tag>}
                        </Space>
                        <Space size={4}>
                          <Switch
                            size="small"
                            checked={!p.disabled}
                            disabled={p.source === 'core'}
                            onChange={(next) => doToggle(p.name, next)}
                          />
                          {p.source === 'market' && (
                            <Dropdown
                              menu={{
                                items: [
                                  { key: 'upgrade', label: '升级…' },
                                  { key: 'uninstall', label: '卸载', danger: true },
                                ],
                                onClick: ({ key }) => {
                                  if (key === 'upgrade') {
                                    setInstallPath('');
                                    setUpgradeName(p.name);
                                    setInstallOpen(true);
                                  } else {
                                    modal.confirm({
                                      title: `卸载 ${p.name}？`,
                                      content: '目录移入 experts/_trash，可手工找回。',
                                      okText: '卸载',
                                      okButtonProps: { danger: true },
                                      cancelText: '取消',
                                      onOk: () => doUninstall(p.name),
                                    });
                                  }
                                },
                              }}
                            >
                              <Button size="small" icon={<EllipsisOutlined />} />
                            </Dropdown>
                          )}
                        </Space>
                      </div>
                      <Typography.Paragraph type="secondary" ellipsis={{ rows: 2 }} style={{ marginBottom: 6, marginTop: 6, minHeight: 40 }}>
                        {comp?.description || p.description || '（无描述）'}
                      </Typography.Paragraph>
                      <Space size={4} wrap>
                        {comp && <Tag color="blue">专家 {comp.experts.length}</Tag>}
                        {comp && <Tag color="cyan">技能 {comp.skills.length}</Tag>}
                        {comp && (comp.chains?.length ?? 0) > 0 && <Tag color="geekblue">链 {comp.chains!.length}</Tag>}
                        {comp && <Tag color="purple">MCP 契约 {comp.mcp_manifests.length}</Tag>}
                        {comp?.requires_credentials.map((r) => (
                          <Tag key={r.type} color={r.satisfied ? 'green' : 'red'}>
                            {r.satisfied ? '✓' : '✗'} 凭证 {r.type}
                          </Tag>
                        ))}
                      </Space>
                    </div>
                  </div>
                </Card>
              );
            })}
            {visibleInstalled.length === 0 && !adminLoading && !loading && (
              <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 40 }}>
                <Empty description={q ? `没有匹配「${q}」的插件` : '暂无已安装插件'} />
              </div>
            )}
          </div>
        </Spin>
      )}

      {/* 市场镜像网格 */}
      {tab !== 'installed' && (
        <>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginTop: 26, marginBottom: 10 }}>
            <Typography.Text strong>市场镜像（{visibleMarket.length}）</Typography.Text>
            <Button size="small" icon={<ReloadOutlined />} onClick={loadMarket}>
              刷新索引
            </Button>
          </div>
          <Spin spinning={marketLoading}>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(430px, 1fr))', gap: 12 }}>
              {visibleMarket.map((e) => (
                <Card key={`${e.category}-${e.id}`} size="small" styles={{ body: { padding: '14px 16px' } }}>
                  <div style={{ display: 'flex', gap: 12, alignItems: 'center' }}>
                    <Tile name={e.name || e.id} />
                    <div style={{ flex: 1, minWidth: 0 }}>
                      <Space size={6}>
                        <b>{e.name}</b>
                        {e.category && <Tag>{e.category}</Tag>}
                      </Space>
                      <Typography.Paragraph type="secondary" style={{ marginBottom: 0, marginTop: 4, fontSize: 12 }}>
                        {e.installable ? '资源 zip 已在本地镜像（convert 归化为 bundle 后可安装）' : '未收割到本地镜像'}
                      </Typography.Paragraph>
                    </div>
                    <Button size="small" icon={<CloudDownloadOutlined />} disabled title="zip 经 convert 归化为 bundle 后，用「安装 bundle」按路径安装">
                      获取
                    </Button>
                  </div>
                </Card>
              ))}
              {visibleMarket.length === 0 && !marketLoading && (
                <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 40 }}>
                  <Empty description="本地无 mirror 索引（make market-harvest 收割后可见）" />
                </div>
              )}
            </div>
          </Spin>
        </>
      )}

      {/* 安装/升级 Modal */}
      <Modal
        title={upgradeName === null ? '安装插件 bundle' : `升级插件：${upgradeName}`}
        open={installOpen}
        onCancel={() => { setInstallOpen(false); setUpgradeName(null); }}
        onOk={() => {
          const p = installPath.trim();
          if (!p) {
            message.warning('请填写 bundle 路径');
            return;
          }
          void doInstall(p, upgradeName);
        }}
        okText={upgradeName === null ? '安装' : '升级'}
        cancelText="取消"
        destroyOnClose
      >
        <Space direction="vertical" size={8} style={{ width: '100%' }}>
          <Typography.Text type="secondary">
            填写服务端可见的 bundle 路径（目录或 zip；zip 顶层为包内容或单层包目录）。
            安装会先物化到 experts/_staging 预检，再原子激活并热重载——校验失败自动回滚，旧视图持续服务。
          </Typography.Text>
          <Input
            placeholder="如 /opt/bundles/demo-pack 或 /opt/bundles/demo-pack.zip"
            value={installPath}
            onChange={(e) => setInstallPath(e.target.value)}
          />
        </Space>
      </Modal>

      {/* 详情抽屉（组成装配图） */}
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
            {(detail.chains?.length ?? 0) > 0 && (
              <Section title={`链（${detail.chains!.length}）`}>
                {detail.chains!.map((slug) => (
                  <Tag key={slug} color="geekblue" style={{ cursor: 'pointer' }} onClick={() => navigate('chains', slug)}>
                    {slug}
                  </Tag>
                ))}
              </Section>
            )}
            <Section title={`技能（${detail.skills.length}）`}>
              {detail.skills.slice(0, 30).map((n) => (
                <Tag key={n} color="cyan" style={{ cursor: 'pointer' }} onClick={() => navigate('skills', n)}>
                  {n}
                </Tag>
              ))}
              {detail.skills.length > 30 && <Typography.Text type="secondary">…共 {detail.skills.length} 个</Typography.Text>}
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
            {detail.changelog && (
              <Section title="变更记录">
                <Typography.Text code>{detail.dir}/{detail.changelog}</Typography.Text>
              </Section>
            )}
          </Space>
        )}
      </Drawer>
        </div>
        )}
      </div>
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

function SectionTitle({ text }: { text: string }) {
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: 12, marginTop: 8, marginBottom: 10 }}>
      <Typography.Text strong>{text}</Typography.Text>
      <div style={{ flex: 1, height: 1, background: 'var(--border-color, #333)' }} />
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
      {catCenters.map((cx, i) => (
        <line key={i} x1={W / 2} y1={rootY + 22} x2={cx} y2={catY} stroke="#d9d9d9" strokeWidth={1.2} />
      ))}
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
      <g>
        <rect x={W / 2 - 70} y={rootY} width={140} height={30} rx={6} fill="#1677ff" />
        <text x={W / 2} y={rootY + 20} textAnchor="middle" fill="#fff" fontSize={13} fontWeight={600}>
          {p.name}{p.version ? ` v${p.version}` : ''}
        </text>
      </g>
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
