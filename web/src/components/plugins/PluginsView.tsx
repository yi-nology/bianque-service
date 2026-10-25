// 插件市场（批次九十二 UI 收敛）：大标题+搜索+已安装单列表卡片网格。管理动作（启停/
// 升级/卸载/安装 bundle）收敛进卡片与「…」菜单；点图标/卡片标题开详情抽屉（装配图）。
// 市场镜像收割线随 bianque-hub 上游化退役——hub 是包内容唯一来源，镜像浏览恒空已摘。
import { App as AntApp, Button, Card, Checkbox, Drawer, Dropdown, Empty, Input, Modal, Space, Spin, Switch, Tabs, Tag, Typography, Upload } from 'antd';
import { EllipsisOutlined, ReloadOutlined, SearchOutlined, UploadOutlined } from '@ant-design/icons';
import { useMemo, useState } from 'react';
import * as pluginsApi from '../../api/plugins';
import { reloadExperts } from '../../api/experts';
import { useAssetNav } from '../../store/assetNavStore';
import type { PluginAdminView, PluginOpView, PluginView } from '../../types/api';
import { errMsg } from '../../api/client';
import { useListResource } from '../../hooks/useListResource';
import { Tile } from '../shared/Tile';
import { SkillsView } from '../skills/SkillsView';
import { McpView } from '../mcp/McpView';

export function PluginsView() {
  const { message, modal } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const [detail, setDetail] = useState<PluginView | null>(null);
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
  const [installOpen, setInstallOpen] = useState(false);
  const [installPath, setInstallPath] = useState('');
  const [installFile, setInstallFile] = useState<File | null>(null);
  // 强制安装（跳过未满足的环境前提 depends_on；批次四百四十二）：
  // 默认关 —— 缺前提即拒（装上去也是半残包）；强装是**明确的例外动作**。
  const [allowMissingDeps, setAllowMissingDeps] = useState(false);
  const [upgradeName, setUpgradeName] = useState<string | null>(null);

  const refetchAll = () => {
    fetchAdmin();
    fetchList();
  };

  const closeInstall = () => {
    setInstallOpen(false);
    setInstallPath('');
    setInstallFile(null);
    setUpgradeName(null);
  };

  const afterInstall = (r: PluginOpView, verb: string) => {
    message.success(`${verb}成功：${r.name}（已热生效）`);
    closeInstall();
    refetchAll();
  };

  // doInstall 安装/升级（批次四百四十三：两处「知情同意」闸的交互闭环）。
  //
  // ⚠️ 闸触发时**不直接报错**⇒ 弹「知情同意」确认（把服务端说的带进来的是什么原样
  // 呈给管理员）⇒ 确认后带 allow_* 标记重试。直接报错的话，管理员只能看到一句
  // 拒绝 ⇒ 既不知道能做什么，也没有出口。
  const doInstall = (
    path: string,
    name: string | null,
    allowMissingDeps = false,
    allowDestructiveTools = false,
  ) => {
    const op =
      name === null
        ? () => pluginsApi.installPlugin(path, undefined, allowMissingDeps, allowDestructiveTools)
        : () => pluginsApi.upgradePlugin(name, path, undefined, allowMissingDeps, allowDestructiveTools);
    return op()
      .then((r) => afterInstall(r, name === null ? '安装' : '升级'))
      .catch((e) => {
        const msg = errMsg(e, name === null ? '安装失败' : '升级失败');
        if (!allowDestructiveTools && msg.includes('变更面（破坏性）工具授权')) {
          modal.confirm({
            title: '该包带入了变更面（破坏性）工具授权',
            content: (
              <div>
                <p style={{ marginBottom: 6 }}>{msg}</p>
                <p style={{ color: 'var(--ant-color-text-tertiary, #999)', fontSize: 12 }}>
                  「装包 = 放开一批工具」——确认知情后再继续。
                </p>
              </div>
            ),
            okText: '知情确认，继续安装',
            cancelText: '取消',
            onOk: () => doInstall(path, name, allowMissingDeps, true),
          });
          return;
        }
        message.error(msg);
      });
  };

  // zip 直传（批次一百四十 G1 按值通道）：远端/容器部署免同机拷文件。
  const doInstallUpload = (
    file: File,
    name: string | null,
    allowMissingDeps = false,
    allowDestructiveTools = false,
  ) => {
    const op =
      name === null
        ? () => pluginsApi.installPluginUpload(file, allowMissingDeps, allowDestructiveTools)
        : () => pluginsApi.upgradePluginUpload(name, file, allowMissingDeps, allowDestructiveTools);
    return op()
      .then((r) => afterInstall(r, name === null ? '安装' : '升级'))
      .catch((e) => {
        const msg = errMsg(e, name === null ? '安装失败' : '升级失败');
        if (!allowDestructiveTools && msg.includes('变更面（破坏性）工具授权')) {
          modal.confirm({
            title: '该包带入了变更面（破坏性）工具授权',
            content: <p style={{ marginBottom: 6 }}>{msg}</p>,
            okText: '知情确认，继续安装',
            cancelText: '取消',
            onOk: () => doInstallUpload(file, name, allowMissingDeps, true),
          });
          return;
        }
        message.error(msg);
      });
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

  // doRollback 回滚到最近一个历史版本（批次四百三十八）：升级/接管后旧版留在
  // experts/_trash/，此前无任何入口能装回去 ⇒ 装到坏包只能手工搬目录。
  const doRollback = (name: string) =>
    pluginsApi
      .rollbackPlugin(name)
      .then(() => {
        message.success(`已回滚 ${name}（当前版本已存入历史版本目录，可再回滚）`);
        refetchAll();
      })
      .catch((e) => message.error(errMsg(e, '回滚失败')));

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
  const visible = adminRows.filter((p) => {
    if (!q) return true;
    const comp = composeByName.get(p.name);
    const hay = [p.name, p.description ?? '', p.version ?? '', ...(comp?.experts ?? []), ...(comp?.skills ?? []), ...(comp?.chains ?? [])]
      .join(' ')
      .toLowerCase();
    return hay.includes(q);
  });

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
          <Button icon={<UploadOutlined />} onClick={() => { setInstallPath(''); setInstallFile(null); setUpgradeName(null); setAllowMissingDeps(false); setInstallOpen(true); }}>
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
        size="large"
        style={{ padding: '0 44px', marginTop: 8, marginBottom: 8 }}
      />
      <div style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}>
        {hub === 'skills' ? (
          <SkillsView />
        ) : hub === 'mcp' ? (
          <McpView />
        ) : (
        <div style={{ flex: 1, overflowY: 'auto', padding: '4px 44px 28px' }}>

      {/* 搜索 + 计数 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 16, marginBottom: 16 }}>
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
          placeholder="搜索插件：名称 / 描述 / 专家 / 技能"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ maxWidth: 560 }}
        />
        <Typography.Text type="secondary" style={{ flexShrink: 0 }}>
          {visible.length}/{adminRows.length} 个插件
        </Typography.Text>
      </div>

      {/* 已安装卡片网格（单列表；点图标/标题开详情抽屉） */}
      <Spin spinning={loading || adminLoading}>
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(430px, 1fr))', gap: 12 }}>
          {visible.map((p) => {
            const comp = composeByName.get(p.name);
            const openDetail = () => {
              if (comp) setDetail(comp);
              else message.info(`${p.name}：登记在册但目录漂移（experts/ 无此包）`);
            };
            const missingCreds = comp?.requires_credentials.filter((r) => !r.satisfied) ?? [];
            const meta = comp
              ? [
                  `${comp.experts.length} 专家`,
                  `${comp.skills.length} 技能`,
                  (comp.chains?.length ?? 0) > 0 ? `${comp.chains!.length} 链` : '',
                  `${comp.mcp_manifests.length} MCP 契约`,
                ].filter(Boolean).join(' · ')
              : '';
            return (
              <Card key={p.name} size="small" styles={{ body: { padding: '14px 16px' } }}>
                <div style={{ display: 'flex', gap: 12 }}>
                  <div onClick={openDetail} style={{ cursor: 'pointer', flexShrink: 0 }} title="查看装配详情">
                    <Tile name={p.name} />
                  </div>
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                      <Space size={6} style={{ minWidth: 0 }}>
                        <b style={{ cursor: 'pointer' }} onClick={openDetail}>{p.name}</b>
                        {p.version && <Typography.Text type="secondary">v{p.version}</Typography.Text>}
                        <Tag color={p.source === 'core' ? 'gold' : 'purple'} style={{ marginRight: 0 }}>{p.source}</Tag>
                        {p.disabled && <Tag color="warning" style={{ marginRight: 0 }}>已禁用</Tag>}
                        {!p.dir_present && <Tag color="red" style={{ marginRight: 0 }}>目录漂移</Tag>}
                        {p.derived_from && <Tag color="geekblue" style={{ marginRight: 0 }}>自 {p.derived_from.pack} v{p.derived_from.version} 派生 · {p.derived_from.expert}</Tag>}
                        {p.derived_stale && <Tag color="orange" style={{ marginRight: 0 }}>源包已更新，建议重派生</Tag>}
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
                                { key: 'rollback', label: '回滚到上一版本' },
                                { key: 'uninstall', label: '卸载', danger: true },
                              ],
                              onClick: ({ key }) => {
                                if (key === 'upgrade') {
                                  setInstallPath('');
                                  setInstallFile(null);
                                  setUpgradeName(p.name);
                                  setInstallOpen(true);
                                } else if (key === 'rollback') {
                                  modal.confirm({
                                    title: `回滚 ${p.name}？`,
                                    content: '换回最近一个历史版本；当前版本存入历史版本目录（回滚可再回滚）。校验不通过将自动还原。',
                                    okText: '回滚',
                                    cancelText: '取消',
                                    onOk: () => doRollback(p.name),
                                  });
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
                    <Typography.Paragraph type="secondary" ellipsis={{ rows: 2 }} style={{ marginBottom: 8, marginTop: 6, minHeight: 40 }}>
                      {comp?.description || p.description || '（无描述）'}
                    </Typography.Paragraph>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {meta}
                      {p.origin ? (meta ? ' · ' : '') + p.origin : ''}
                      {p.fingerprint ? (meta || p.origin ? ' · ' : '') + '指纹 ' + p.fingerprint.slice(0, 12) : ''}
                    </Typography.Text>
                    {/* 包级工具授权面（批次四百四十三，供应链透明面）：「装这个包 = 放开了
                        这些工具」的如实呈现——per-expert 的最小权限 lint 看单个专家，
                        这里看**包整体**放开了什么（尤其变更面工具）。 */}
                    {p.tool_surface && p.tool_surface.grants > 0 && (
                      <div style={{ marginTop: 6 }}>
                        <Tag color={p.tool_surface.destructive?.length ? 'orange' : 'default'} style={{ marginRight: 0 }}>
                          工具面 {p.tool_surface.servers?.length ?? 0} server / {p.tool_surface.grants} 授权
                          {p.tool_surface.destructive?.length
                            ? ` / ${p.tool_surface.destructive.length} 变更面`
                            : ''}
                        </Tag>
                        {p.tool_surface.destructive?.slice(0, 3).map((d) => (
                          <Tag key={d} color="red" style={{ marginRight: 0 }}>{d}</Tag>
                        ))}
                      </div>
                    )}
                    {missingCreds.length > 0 && (
                      <div style={{ marginTop: 6 }}>
                        {missingCreds.map((r) => (
                          <Tag key={r.type} color="red">缺凭证 {r.type}</Tag>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              </Card>
            );
          })}
          {visible.length === 0 && !adminLoading && !loading && (
            <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 40 }}>
              <Empty description={q ? `没有匹配「${q}」的插件` : '暂无已安装插件'} />
            </div>
          )}
        </div>
      </Spin>

      {/* 安装/升级 Modal */}
      <Modal
        title={upgradeName === null ? '安装插件 bundle' : `升级插件：${upgradeName}`}
        open={installOpen}
        onCancel={closeInstall}
        onOk={() => {
          if (installFile) {
            void doInstallUpload(installFile, upgradeName, allowMissingDeps);
            return;
          }
          const p = installPath.trim();
          if (!p) {
            message.warning('请上传 zip 或填写 bundle 路径');
            return;
          }
          void doInstall(p, upgradeName, allowMissingDeps);
        }}
        okText={upgradeName === null ? '安装' : '升级'}
        cancelText="取消"
        destroyOnClose
      >
        <Space direction="vertical" size={8} style={{ width: '100%' }}>
          <Typography.Text type="secondary">
            二选一：<b>上传 zip</b>（按值直传，远端/容器部署免拷文件，50MB 上限）或填写
            <b>服务端可见路径</b>（须与扁鹊实例同机）。两种通道同走原子安装：物化到
            experts/_staging 预检 → 激活+热重载，校验失败自动回滚，旧视图持续服务。
          </Typography.Text>
          <Upload
            accept=".zip"
            maxCount={1}
            beforeUpload={() => false}
            onRemove={() => setInstallFile(null)}
            onChange={(info) => setInstallFile(info.fileList.length > 0 ? (info.fileList[0].originFileObj ?? null) : null)}
          >
            <Button icon={<UploadOutlined />}>选择 zip 包</Button>
          </Upload>
          <Input
            placeholder="或填服务端路径：/opt/bundles/demo-pack(.zip)"
            value={installPath}
            onChange={(e) => setInstallPath(e.target.value)}
          />
          <Checkbox
            checked={allowMissingDeps}
            onChange={(e) => setAllowMissingDeps(e.target.checked)}
          >
            强制安装（忽略未满足的环境前提：缺依赖时装上去是半残包，运行时才暴露）
          </Checkbox>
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
              <Section title={`工作流（${detail.chains!.length}）`}>
                {detail.chains!.map((slug) => (
                  <Tag key={slug} color="geekblue" style={{ cursor: 'pointer' }} onClick={() => navigate('workflows', slug)}>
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

// ── 装配图（分层 SVG，零依赖）：插件包 → 组成四类 → 外部依赖（凭证前提/MCP 依赖按满足态着色）──

const CAT_NODES: Array<{ key: 'experts' | 'skills' | 'mcp_manifests' | 'credential_types'; label: string; color: string }> = [
  { key: 'experts', label: '专家', color: 'var(--fn-color-brand)' },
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
        <rect x={W / 2 - 70} y={rootY} width={140} height={30} rx={6} fill="var(--fn-color-brand)" />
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
