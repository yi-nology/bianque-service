// PluginDetailDrawer 接线测试（批598E）：管理视图带 user_config_schema ⇒ 渲染「配置」
// 分节（表单可用）；未声明 ⇒ 分节不渲染（零噪声）。渲染门=admin.user_config_schema?.length，
// 配置数据由分节自拉（GET user-config）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import type { PluginAdminView, PluginUserConfigOptionView, PluginView } from '../../types/api';
import { PluginDetailDrawer } from './PluginDetailDrawer';

const comp = (over: Partial<PluginView>): PluginView => ({
  name: 'demo',
  dir: 'experts/demo',
  version: '1.0.0',
  description: '演示包',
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

const admin = (over: Partial<PluginAdminView>): PluginAdminView => ({
  name: 'demo',
  source: 'market',
  origin: '',
  version: '1.0.0',
  description: '演示包',
  disabled: false,
  experts: [],
  fingerprint: 'deadbeef',
  installed_at: '2026-11-18T00:00:00Z',
  dir_present: true,
  diagnostics: [],
  ...over,
});

const schema: PluginUserConfigOptionView[] = [
  { key: 'endpoint', label: '服务地址', type: 'string', required: true, sensitive: false, default: '' },
];

function mount(detail: PluginView | null, adminView: PluginAdminView | null) {
  return render(
    <AntApp>
      <PluginDetailDrawer detail={detail} admin={adminView} diagnostics={[]} onClose={() => {}} />
    </AntApp>,
  );
}

beforeAll(() => {
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('PluginDetailDrawer × 配置分节接线', () => {
  it('admin 带 user_config_schema ⇒ 渲染配置分节（schema 字段出表单）', async () => {
    vi.spyOn(await import('../../api/plugins'), 'getPluginUserConfig').mockResolvedValue({
      values: { endpoint: 'https://host' },
      schema,
      config_incomplete: false,
      missing_required: [],
    });
    mount(comp({}), admin({ user_config_schema: schema, user_config_values: { endpoint: 'https://host' } }));
    expect(await screen.findByText('服务地址')).toBeTruthy();
    // 配置表单在位（Drawer 经 portal 渲染到 body——查 document 而非 render container；
    // 抽屉内唯一的 ant-form 即配置表单）
    expect(document.querySelector('.ant-form')).not.toBeNull();
  });

  it('admin 未声明 user_config（无 schema）⇒ 配置分节不渲染（抽屉内无表单）', async () => {
    mount(comp({}), admin({}));
    // 抽屉本体（portal 在 body）照常渲染，仅配置分节缺席
    expect(await screen.findByText('装配图')).toBeTruthy();
    expect(document.querySelector('.ant-form')).toBeNull();
    expect(screen.queryByText('服务地址')).toBeNull();
  });

  it('detail 缺席（抽屉收起）⇒ 抽屉体不渲染', () => {
    mount(null, admin({ user_config_schema: schema }));
    expect(screen.queryByText('装配图')).toBeNull();
  });
});
