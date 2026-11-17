// pluginManagementStore：清单/组成双拉、操作队列与披露分类、诊断摘要聚合（批597）。
// mock 手法沿用 expertsStore.test.ts（vi.spyOn 动态 import 的 api 模块命名空间）。
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { usePluginManagementStore, selectVisiblePlugins, selectDiagnosticsSummary } from './pluginManagementStore';
import type { PluginAdminView, PluginView } from '../types/api';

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
  skills: [],
  mcp_manifests: [],
  credential_types: [],
  requires_credentials: [],
  depends_skills: [],
  depends_mcp: [],
  provides_skills: [],
  provides_experts: [],
  changelog: '',
  chains: [],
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
  });
});
