// pluginManagementStore：清单/组成双拉、操作队列与披露分类、诊断摘要聚合（批597）
// + 市场切片（批598 A：目录拉取/按名安装/搜索过滤）。
// mock 手法沿用 expertsStore.test.ts（vi.spyOn 动态 import 的 api 模块命名空间）。
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  usePluginManagementStore,
  selectVisiblePlugins,
  selectDiagnosticsSummary,
  selectMarketVisible,
} from './pluginManagementStore';
import type { MarketEntryView, PluginAdminView, PluginView } from '../types/api';

const admin = (over: Partial<PluginAdminView>): PluginAdminView => ({
  name: 'os-basics',
  source: 'market',
  origin: '',
  version: '1.0.0',
  description: '基础运维包',
  disabled: false,
  experts: [],
  fingerprint: 'deadbeef',
  installed_at: '2026-11-18T00:00:00Z',
  dir_present: true,
  diagnostics: [],
  ...over,
});

const comp = (over: Partial<PluginView>): PluginView => ({
  name: 'os-basics',
  dir: 'experts/os-basics',
  version: '1.0.0',
  description: '基础运维包',
  api_version: 1,
  experts: [],
  requires_credentials: [],
  skills: [],
  mcp_manifests: [],
  credential_types: [],
  depends_skills: [],
  depends_mcp: [],
  provides_skills: [],
  provides_experts: [],
  changelog: '',
  chains: [],
  ...over,
});

const entry = (over: Partial<MarketEntryView>): MarketEntryView => ({
  id: 'demo',
  name: 'demo',
  category: '',
  installable: true,
  version: '1.2.0',
  api_version: 1,
  description: '演示包',
  experts: [],
  requires_credentials: [],
  user_config: 0,
  skills: 0,
  changes: 0,
  chain: false,
  installed: false,
  installed_version: '',
  ...over,
});

describe('pluginManagementStore', () => {
  beforeEach(() => {
    usePluginManagementStore.setState({
      plugins: [],
      components: [],
      loading: false,
      fetchError: null,
      operations: [],
      togglingPluginName: null,
      searchQuery: '',
      activeTab: 'plugins',
      detailName: null,
      marketEntries: [],
      marketLoading: false,
      marketFetchError: null,
      marketHubUrl: '',
      marketView: 'installed',
      marketQuery: '',
    });
    vi.restoreAllMocks();
  });

  it('fetchAll 成功：plugins/components 落位、loading false', async () => {
    vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({
      plugins: [admin({ name: 'os-basics' })],
    });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({
      plugins: [comp({ name: 'os-basics', experts: ['io-analysis'] })],
    });
    await usePluginManagementStore.getState().fetchAll();
    const s = usePluginManagementStore.getState();
    expect(s.loading).toBe(false);
    expect(s.fetchError).toBeNull();
    expect(s.plugins.map((p) => p.name)).toEqual(['os-basics']);
    expect(s.components[0].experts).toEqual(['io-analysis']);
  });

  it('fetchAll 失败：fetchError 有值、loading false（不静默伪装空清单）', async () => {
    vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockRejectedValue(new Error('503 unavailable'));
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    await usePluginManagementStore.getState().fetchAll();
    const s = usePluginManagementStore.getState();
    expect(s.loading).toBe(false);
    expect(s.fetchError).toBe('503 unavailable');
    expect(s.plugins).toEqual([]);
  });

  it('runOperation 成功：队列 running→success，且fetchAll 被再次调用', async () => {
    const adminSpy = vi
      .spyOn(await import('../api/plugins'), 'listPluginAdmin')
      .mockResolvedValue({ plugins: [admin({})] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [comp({})] });
    await usePluginManagementStore.getState().fetchAll();
    expect(adminSpy).toHaveBeenCalledTimes(1);

    const fn = vi.fn().mockResolvedValue({ ok: true, name: 'demo', plugin: admin({ name: 'demo' }) });
    const r = await usePluginManagementStore.getState().runOperation('uninstall', '卸载 demo', fn);
    expect(r.ok).toBe(true);
    expect(fn).toHaveBeenCalledTimes(1);
    // 队列终态 success（成功后不自动清队，留给组件层展示后 dismiss/批量清理）
    const ops = usePluginManagementStore.getState().operations;
    expect(ops).toHaveLength(1);
    expect(ops[0].status).toBe('success');
    expect(ops[0].kind).toBe('uninstall');
    // 成功后重拉真值（void 异步发起，落一拍微任务再断言）
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(adminSpy).toHaveBeenCalledTimes(2);
  });

  it('runOperation 失败（环境前提未满足）：ok=false、consent=missing_deps、队列 error 态', async () => {
    vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    const fn = vi.fn().mockRejectedValue(new Error('包 demo 的环境前提未满足：MCP alpha ≥1.2'));
    const r = await usePluginManagementStore.getState().runOperation('install', '安装 demo', fn);
    expect(r.ok).toBe(false);
    expect(r.consent).toBe('missing_deps');
    expect(r.error).toContain('环境前提未满足');
    const ops = usePluginManagementStore.getState().operations;
    expect(ops[0].status).toBe('error');
    expect(ops[0].error).toContain('环境前提未满足');
  });

  it('runOperation 失败（带入变更面工具授权）：consent=destructive_tools', async () => {
    vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    const fn = vi
      .fn()
      .mockRejectedValue(new Error('包 demo 带入变更面（破坏性）工具授权：browser-ops/browser_eval'));
    const r = await usePluginManagementStore.getState().runOperation('upgrade', '升级 demo', fn);
    expect(r.ok).toBe(false);
    expect(r.consent).toBe('destructive_tools');
    expect(usePluginManagementStore.getState().operations[0].status).toBe('error');
  });

  it('classifyError 三类词面逐字判定（词面沿用旧组件 doInstall catch 分支）', () => {
    const { classifyError } = usePluginManagementStore.getState();
    expect(classifyError('包 demo 带入变更面（破坏性）工具授权：browser-ops/browser_eval').kind).toBe('destructive_tools');
    expect(classifyError('包 demo 的环境前提未满足：缺技能 x').kind).toBe('missing_deps');
    expect(classifyError('403 forbidden').kind).toBe('generic');
    // rawMsg 原样透传（组件层弹披露 Modal 时要原呈服务端原文）
    expect(classifyError('任意原文').rawMsg).toBe('任意原文');
  });

  it('selectVisiblePlugins：searchQuery 过滤（experts 词面命中、大小写不敏感）+ 空查询全量', () => {
    usePluginManagementStore.setState({
      plugins: [admin({ name: 'os-basics', description: '基础运维包' }), admin({ name: 'web-ops', description: 'Web 运维包' })],
      components: [comp({ name: 'os-basics', experts: ['io-analysis'] }), comp({ name: 'web-ops', experts: [] })],
    });
    const s = usePluginManagementStore.getState();
    // 空查询全量
    expect(selectVisiblePlugins(s)).toHaveLength(2);
    // 组成面 experts 词面命中（登记视图自身字段没有这个词）
    usePluginManagementStore.setState({ searchQuery: 'io-analysis' });
    expect(selectVisiblePlugins(usePluginManagementStore.getState()).map((p) => p.name)).toEqual(['os-basics']);
    // 大小写不敏感 + 前后空白裁剪
    usePluginManagementStore.setState({ searchQuery: '  IO-Analysis ' });
    expect(selectVisiblePlugins(usePluginManagementStore.getState()).map((p) => p.name)).toEqual(['os-basics']);
    // 登记面 description 词面
    usePluginManagementStore.setState({ searchQuery: 'web 运维' });
    expect(selectVisiblePlugins(usePluginManagementStore.getState()).map((p) => p.name)).toEqual(['web-ops']);
    // 无命中
    usePluginManagementStore.setState({ searchQuery: '不存在' });
    expect(selectVisiblePlugins(usePluginManagementStore.getState())).toEqual([]);
  });

  it('selectDiagnosticsSummary：只聚合 warning、同 code 计数、按首次出现顺序', () => {
    usePluginManagementStore.setState({
      plugins: [
        admin({
          name: 'os-basics',
          diagnostics: [
            { code: 'dir_missing', severity: 'warning', detail: '目录漂移' },
            { code: 'register_missing', severity: 'informational', detail: '自愈观测' },
          ],
        }),
        admin({
          name: 'web-ops',
          diagnostics: [{ code: 'dir_missing', severity: 'warning', detail: '目录漂移' }],
        }),
      ],
    });
    expect(selectDiagnosticsSummary(usePluginManagementStore.getState())).toEqual([
      { code: 'dir_missing', severity: 'warning', count: 2 },
    ]);
    // 无 warning 时摘要为空
    usePluginManagementStore.setState({
      plugins: [admin({ diagnostics: [{ code: 'register_missing', severity: 'informational', detail: 'x' }] })],
    });
    expect(selectDiagnosticsSummary(usePluginManagementStore.getState())).toEqual([]);
  });

  it('队列管理：dismissOperation 移除单条、clearFinishedOperations 只留 running', async () => {
    vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    const st = usePluginManagementStore.getState();
    let release!: () => void;
    const gate = new Promise<void>((resolve) => (release = resolve));
    // 并发入队两条：p1 卡闸门验证「running 项不被清理」
    const p1 = st.runOperation('toggle', '启停 a', () => gate);
    const p2 = st.runOperation('reload', '重载', () => Promise.resolve());
    release();
    await Promise.all([p1, p2]);
    const ops = usePluginManagementStore.getState().operations;
    expect(ops).toHaveLength(2);
    usePluginManagementStore.getState().dismissOperation(ops[0].id);
    expect(usePluginManagementStore.getState().operations.map((o) => o.label)).toEqual(['重载']);
    // 全部已终态 ⇒ 清理后队列为空
    usePluginManagementStore.getState().clearFinishedOperations();
    expect(usePluginManagementStore.getState().operations).toEqual([]);
  });

  it('UI 态 setters：tab/query/detail/toggling 落位', () => {
    const st = usePluginManagementStore.getState();
    st.setActiveTab('skills');
    st.setSearchQuery('k8s');
    st.setDetailName('os-basics');
    st.setToggling('os-basics');
    expect(usePluginManagementStore.getState().activeTab).toBe('skills');
    expect(usePluginManagementStore.getState().searchQuery).toBe('k8s');
    expect(usePluginManagementStore.getState().detailName).toBe('os-basics');
    expect(usePluginManagementStore.getState().togglingPluginName).toBe('os-basics');
    st.setToggling(null);
    expect(usePluginManagementStore.getState().togglingPluginName).toBeNull();
    // 市场切片分段与搜索词（批598 A）
    st.setMarketView('market');
    st.setMarketQuery('os-basics');
    expect(usePluginManagementStore.getState().marketView).toBe('market');
    expect(usePluginManagementStore.getState().marketQuery).toBe('os-basics');
  });

  // ── 市场切片（批598 A）──

  it('fetchMarket 成功：entries/hubUrl 落位、loading false、fetchError 清空', async () => {
    vi.spyOn(await import('../api/plugins'), 'listMarket').mockResolvedValue({
      entries: [entry({ name: 'demo', installed: true, installed_version: '1.0.0', version_stale: true })],
      hub_url: 'https://hub.example',
      generated_at: '2026-11-18T00:00:00Z',
    });
    await usePluginManagementStore.getState().fetchMarket();
    const s = usePluginManagementStore.getState();
    expect(s.marketLoading).toBe(false);
    expect(s.marketFetchError).toBeNull();
    expect(s.marketHubUrl).toBe('https://hub.example');
    expect(s.marketEntries).toHaveLength(1);
    expect(s.marketEntries[0].version_stale).toBe(true);
  });

  it('fetchMarket 失败：marketFetchError 有值、loading false（不弹 UI、不伪装空目录）', async () => {
    vi.spyOn(await import('../api/plugins'), 'listMarket').mockRejectedValue(new Error('502 市场来源不可用'));
    await usePluginManagementStore.getState().fetchMarket();
    const s = usePluginManagementStore.getState();
    expect(s.marketLoading).toBe(false);
    expect(s.marketFetchError).toBe('502 市场来源不可用');
    expect(s.marketEntries).toEqual([]);
  });

  it('installFromMarket 成功：走 install 端点，fetchAll+fetchMarket 均被再次调用', async () => {
    const adminSpy = vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    const marketSpy = vi
      .spyOn(await import('../api/plugins'), 'listMarket')
      .mockResolvedValue({ entries: [], hub_url: '', generated_at: '' });
    const installSpy = vi
      .spyOn(await import('../api/plugins'), 'installMarketPlugin')
      .mockResolvedValue({ ok: true, name: 'demo', plugin: admin({ name: 'demo' }) });

    const r = await usePluginManagementStore.getState().installFromMarket('demo');
    expect(r.ok).toBe(true);
    expect(installSpy).toHaveBeenCalledWith('demo', false);
    // runOperation 成功后 fetchAll（已安装徽标）+ installFromMarket 追加 fetchMarket（市场徽标）
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(adminSpy).toHaveBeenCalledTimes(1);
    expect(marketSpy).toHaveBeenCalledTimes(1);
    // 操作队列落 success（kind=install，label 带市场词面）
    const ops = usePluginManagementStore.getState().operations;
    expect(ops[0].kind).toBe('install');
    expect(ops[0].label).toBe('安装（市场） demo');
    expect(ops[0].status).toBe('success');
  });

  it('installFromMarket 破坏性拒绝：consent=destructive_tools 透传、allow 标志随重试上送', async () => {
    vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listMarket').mockResolvedValue({ entries: [], hub_url: '', generated_at: '' });
    const installSpy = vi
      .spyOn(await import('../api/plugins'), 'installMarketPlugin')
      .mockRejectedValueOnce(new Error('包 demo 带入变更面（破坏性）工具授权：browser-ops/browser_eval'))
      .mockResolvedValue({ ok: true, name: 'demo', plugin: admin({ name: 'demo' }) });

    const st = usePluginManagementStore.getState();
    const r1 = await st.installFromMarket('demo');
    expect(r1.ok).toBe(false);
    expect(r1.consent).toBe('destructive_tools');
    // 披露确认后的重试带 allowDestructiveTools=true（服务端 consent 通道补字段前该键
    // 被忽略——api 层注释；此处钉的是前端链路把标志带到了端点调用面）
    const r2 = await st.installFromMarket('demo', true);
    expect(r2.ok).toBe(true);
    expect(installSpy).toHaveBeenNthCalledWith(1, 'demo', false);
    expect(installSpy).toHaveBeenNthCalledWith(2, 'demo', true);
  });

  it('upgradeFromMarket 成功：走市场升级端点，fetchAll+fetchMarket 均被再次调用', async () => {
    const adminSpy = vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    const marketSpy = vi
      .spyOn(await import('../api/plugins'), 'listMarket')
      .mockResolvedValue({ entries: [], hub_url: '', generated_at: '' });
    const upgradeSpy = vi
      .spyOn(await import('../api/plugins'), 'upgradeMarketPlugin')
      .mockResolvedValue({ ok: true, name: 'demo', plugin: admin({ name: 'demo' }) });

    const r = await usePluginManagementStore.getState().upgradeFromMarket('demo');
    expect(r.ok).toBe(true);
    expect(upgradeSpy).toHaveBeenCalledWith('demo', false);
    // 与 installFromMarket 同款双刷：runOperation 成功后 fetchAll（已安装徽标/版本）+
    // upgradeFromMarket 追加 fetchMarket（可升级橙徽标消失）
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(adminSpy).toHaveBeenCalledTimes(1);
    expect(marketSpy).toHaveBeenCalledTimes(1);
    // 操作队列落 success（kind=upgrade 复用既有词条，label 带市场词面）
    const ops = usePluginManagementStore.getState().operations;
    expect(ops[0].kind).toBe('upgrade');
    expect(ops[0].label).toBe('升级（市场） demo');
    expect(ops[0].status).toBe('success');
  });

  it('upgradeFromMarket 破坏性拒绝：consent=destructive_tools 透传、allow 标志随重试上送', async () => {
    vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listMarket').mockResolvedValue({ entries: [], hub_url: '', generated_at: '' });
    const upgradeSpy = vi
      .spyOn(await import('../api/plugins'), 'upgradeMarketPlugin')
      .mockRejectedValueOnce(new Error('包 demo 带入变更面（破坏性）工具授权：browser-ops/browser_eval'))
      .mockResolvedValue({ ok: true, name: 'demo', plugin: admin({ name: 'demo' }) });

    const st = usePluginManagementStore.getState();
    const r1 = await st.upgradeFromMarket('demo');
    expect(r1.ok).toBe(false);
    expect(r1.consent).toBe('destructive_tools');
    // 披露确认后的重试带 allowDestructiveTools=true（闸门词面↔req 字段↔服务面透传三件套）
    const r2 = await st.upgradeFromMarket('demo', true);
    expect(r2.ok).toBe(true);
    expect(upgradeSpy).toHaveBeenNthCalledWith(1, 'demo', false);
    expect(upgradeSpy).toHaveBeenNthCalledWith(2, 'demo', true);
  });

  it('selectMarketVisible：marketQuery 过滤 name/description/experts 词面 + 空查询全量', () => {
    usePluginManagementStore.setState({
      marketEntries: [
        entry({ name: 'os-basics', description: '基础运维包', experts: ['io-analysis'] }),
        entry({ name: 'web-ops', description: 'Web 运维包', experts: [] }),
      ],
    });
    // 空查询全量
    expect(selectMarketVisible(usePluginManagementStore.getState())).toHaveLength(2);
    // name 词面
    usePluginManagementStore.setState({ marketQuery: 'web-ops' });
    expect(selectMarketVisible(usePluginManagementStore.getState()).map((e) => e.name)).toEqual(['web-ops']);
    // description 词面 + 大小写/空白裁剪
    usePluginManagementStore.setState({ marketQuery: '  基础运维 ' });
    expect(selectMarketVisible(usePluginManagementStore.getState()).map((e) => e.name)).toEqual(['os-basics']);
    // experts 词面（市场行自带 experts 数组，直接命中）
    usePluginManagementStore.setState({ marketQuery: 'IO-Analysis' });
    expect(selectMarketVisible(usePluginManagementStore.getState()).map((e) => e.name)).toEqual(['os-basics']);
    // 无命中
    usePluginManagementStore.setState({ marketQuery: '不存在' });
    expect(selectMarketVisible(usePluginManagementStore.getState())).toEqual([]);
  });

  // ── 包用户配置切片（批598E）──

  it('saveUserConfig 成功：走 config 端点（values 原样上送）、队列 success、成功后 refetchAll', async () => {
    const adminSpy = vi
      .spyOn(await import('../api/plugins'), 'listPluginAdmin')
      .mockResolvedValue({ plugins: [admin({})] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [comp({})] });
    const setSpy = vi
      .spyOn(await import('../api/plugins'), 'setPluginUserConfig')
      .mockResolvedValue({ ok: true, name: 'demo', plugin: admin({ name: 'demo' }) });
    await usePluginManagementStore.getState().fetchAll();

    const values = { endpoint: 'https://host', insecure: 'true', token: '__redacted__' };
    const r = await usePluginManagementStore.getState().saveUserConfig('demo', values);
    expect(r.ok).toBe(true);
    expect(setSpy).toHaveBeenCalledWith('demo', values);
    // 操作队列：kind=config、label 带「配置」词面、终态 success
    const ops = usePluginManagementStore.getState().operations;
    expect(ops[0].kind).toBe('config');
    expect(ops[0].label).toBe('配置 demo');
    expect(ops[0].status).toBe('success');
    // 成功后重拉真值（打码回显与 config_incomplete 徽标随之刷新）
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(adminSpy).toHaveBeenCalledTimes(2);
  });

  it('saveUserConfig 失败：OP_FALLBACK 有 config 词条（非 Error 拒绝回落「配置保存失败」）；Error 拒绝透传服务端可读原文', async () => {
    vi.spyOn(await import('../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    const setSpy = vi.spyOn(await import('../api/plugins'), 'setPluginUserConfig');
    // 非 Error throw：errMsg 取不到 message ⇒ 落 OP_FALLBACK 的 config 词条
    setSpy.mockRejectedValueOnce('boom');
    const r1 = await usePluginManagementStore.getState().saveUserConfig('demo', { endpoint: 'x' });
    expect(r1.ok).toBe(false);
    expect(r1.error).toBe('配置保存失败');
    // Error throw（服务端 400 可读错误）：原文透传给组件层，不覆盖
    setSpy.mockRejectedValueOnce(new Error('配置键 endpoint 为必填项，不能缺失'));
    const r2 = await usePluginManagementStore.getState().saveUserConfig('demo', {});
    expect(r2.ok).toBe(false);
    expect(r2.error).toContain('必填项，不能缺失');
    // 配置失败不属披露面（generic）⇒ 无 consent
    expect(r2.consent).toBeUndefined();
    expect(usePluginManagementStore.getState().operations[0].status).toBe('error');
  });
});

// 批613 实弹：后端 diagnostics=null 时 selectDiagnosticsSummary 不得崩（?? [] 兜底）。
describe('selectDiagnosticsSummary null 兜底', () => {
  it('diagnostics=null 不崩且不产生摘要行', () => {
    const s = {
      ...usePluginManagementStore.getState(),
      plugins: [
        // 模拟旧后端/异常形状：diagnostics 为 null
        { name: 'x', diagnostics: null } as unknown as PluginAdminView,
        { name: 'y', diagnostics: [{ code: 'pack_manifest_missing', severity: 'warning', detail: '' }] } as unknown as PluginAdminView,
      ],
    };
    const rows = selectDiagnosticsSummary(s);
    expect(rows).toEqual([{ code: 'pack_manifest_missing', severity: 'warning', count: 1 }]);
  });
});
