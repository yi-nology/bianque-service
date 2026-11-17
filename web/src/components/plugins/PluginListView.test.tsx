// PluginListView 组件测试（批597）：搜索过滤（store setState 注入）、页级诊断横幅
// 触发、目录漂移如实提示、计数与空态词面。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import type { PluginAdminView, PluginView } from '../../types/api';
import { PluginListView } from './PluginListView';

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

function resetStore(plugins: PluginAdminView[], components: PluginView[], extra: Record<string, unknown> = {}) {
  usePluginManagementStore.setState({
    plugins,
    components,
    loading: false,
    fetchError: null,
    searchQuery: '',
    detailName: null,
    ...extra,
  });
}

function mount(onUpgrade: (name: string) => void = vi.fn()) {
  return render(
    <AntApp>
      <PluginListView onUpgrade={onUpgrade} />
    </AntApp>,
  );
}

beforeAll(() => {
  // antd 响应式观察器在 jsdom 无 matchMedia（仓内组件测试通用垫法，同 McpView.test）。
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  resetStore([], []);
});

describe('PluginListView', () => {
  it('搜索过滤：命中组成面技能只留对应卡片，计数同步；无命中出空态词面', () => {
    resetStore(
      [admin({ name: 'os-basics' }), admin({ name: 'obs-insight' })],
      [
        comp({ name: 'os-basics', experts: ['io-analysis'] }),
        comp({ name: 'obs-insight', experts: ['metrics-watch'] }),
      ],
    );
    mount();
    expect(screen.getByText('os-basics')).toBeTruthy();
    expect(screen.getByText('obs-insight')).toBeTruthy();
    expect(screen.getByText('2/2 个插件')).toBeTruthy();

    fireEvent.change(screen.getByPlaceholderText('搜索插件：名称 / 描述 / 专家 / 技能'), {
      target: { value: 'io-analysis' },
    });
    // os-basics 的组成面含该专家 ⇒ 只留它；obs-insight 被滤掉
    expect(screen.getByText('os-basics')).toBeTruthy();
    expect(screen.queryByText('obs-insight')).toBeNull();
    expect(screen.getByText('1/2 个插件')).toBeTruthy();

    // 无命中 → 空态词面带查询词
    fireEvent.change(screen.getByPlaceholderText('搜索插件：名称 / 描述 / 专家 / 技能'), {
      target: { value: 'zzz-无匹配' },
    });
    expect(screen.getByText('没有匹配「zzz-无匹配」的插件')).toBeTruthy();
  });

  it('有 warning 对账诊断时页级横幅出现（code ×count 摘要）', () => {
    resetStore(
      [
        admin({ name: 'os-basics', diagnostics: [{ code: 'fingerprint_drift', severity: 'warning', detail: '已刷新' }] }),
        admin({ name: 'obs-insight' }),
      ],
      [],
    );
    mount();
    expect(screen.getByText('部分插件登记与 experts/ 实盘不一致（需人工处理）')).toBeTruthy();
    expect(screen.getByText('fingerprint_drift ×1')).toBeTruthy();
  });

  it('无 warning 诊断时页级横幅不出现', () => {
    resetStore(
      [admin({ name: 'os-basics', diagnostics: [{ code: 'register_missing', severity: 'informational', detail: '已补登' }] })],
      [comp({})],
    );
    mount();
    expect(screen.queryByText('部分插件登记与 experts/ 实盘不一致（需人工处理）')).toBeNull();
    // informational chips 仍在卡片上（已自愈观测）
    expect(screen.getByText('已自愈 register_missing')).toBeTruthy();
  });

  it('组成视图在位：点卡片名开详情抽屉（装配图 SVG 在场）', () => {
    resetStore([admin({ name: 'os-basics' })], [comp({ name: 'os-basics' })]);
    mount();
    fireEvent.click(screen.getByText('os-basics'));
    expect(screen.getByRole('img', { name: 'os-basics 装配图' })).toBeTruthy();
  });

  it('目录漂移（组成视图缺）：点卡片名不开抽屉、如实提示', async () => {
    resetStore([admin({ name: 'ghost-pack', dir_present: false })], []);
    mount();
    fireEvent.click(screen.getByText('ghost-pack'));
    expect(screen.queryByRole('img', { name: 'ghost-pack 装配图' })).toBeNull();
    expect(await screen.findByText('ghost-pack：登记在册但目录漂移（experts/ 无此包）')).toBeTruthy();
  });
});
