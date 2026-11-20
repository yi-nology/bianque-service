// PluginCard 组件测试（批597）：对账诊断 chips 呈现、core 包保护（Switch disabled +
// 无管理菜单）、market 包菜单回调、启停防双击（togglingPluginName 命中即禁用）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import { useAuthStore } from '../../store/authStore';
import type { PluginAdminView, PluginView } from '../../types/api';
import { PluginCard } from './PluginCard';

const admin = (over: Partial<PluginAdminView> = {}): PluginAdminView => ({
  name: 'demo-pack',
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

const comp = (over: Partial<PluginView> = {}): PluginView => ({
  name: 'demo-pack',
  dir: 'experts/demo-pack',
  version: '1.0.0',
  description: '演示包组成视图',
  api_version: 1,
  experts: ['io-analysis'],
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

// 显式不标注返回类型：让推断出的 vi.fn() Mock 直接可断言，同时天然可赋给 PluginCardOps。
const ops = () => ({
  onOpenDetail: vi.fn(),
  onToggle: vi.fn(),
  onUpgrade: vi.fn(),
  onRollback: vi.fn(),
  onUninstall: vi.fn(),
});

beforeAll(() => {
  // 本页是管理面：角色置 admin（批次六百二十六起全局启停开关对非 admin 禁用）。
  useAuthStore.setState({ role: 'admin' });
  // antd 响应式观察器在 jsdom 无 matchMedia（仓内组件测试通用垫法，同 McpView.test）。
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  usePluginManagementStore.setState({ togglingPluginName: null });
});

describe('PluginCard', () => {
  it('core 包保护语义：Switch disabled 且无管理菜单（升级/回滚/卸载仅 market 包）', () => {
    const o = ops();
    render(<PluginCard p={admin({ name: 'core-pack', source: 'core' })} comp={comp({ name: 'core-pack' })} ops={o} />);
    const sw = screen.getByRole('switch') as HTMLButtonElement;
    expect(sw.disabled).toBe(true);
    // 无「…」菜单按钮（EllipsisOutlined 图标按钮 absent）
    expect(screen.queryByRole('button', { name: /ellipsis/i })).toBeNull();
  });

  it('market 包：诊断 chips 呈现（warning 橙色 / informational 已自愈）', () => {
    render(
      <PluginCard
        p={admin({
          diagnostics: [
            { code: 'dir_missing', severity: 'warning', detail: '登记在册但目录缺失' },
            { code: 'fingerprint_drift', severity: 'informational', detail: '已刷新' },
          ],
        })}
        comp={comp()}
        ops={ops()}
      />,
    );
    expect(screen.getByText('dir_missing').className).toContain('ant-tag-orange');
    expect(screen.getByText('已自愈 fingerprint_drift')).toBeTruthy();
  });

  it('market 包：菜单有升级/回滚/卸载；点卸载回调 onUninstall(name)', async () => {
    const o = ops();
    render(<PluginCard p={admin({ name: 'demo-pack' })} comp={comp()} ops={o} />);
    const sw = screen.getByRole('switch') as HTMLButtonElement;
    expect(sw.disabled).toBe(false);
    // hover 打开「…」下拉菜单（antd Dropdown hover 触发）
    fireEvent.mouseEnter(screen.getByRole('button', { name: /ellipsis/i }));
    fireEvent.click(await screen.findByText('卸载'));
    expect(o.onUninstall).toHaveBeenCalledWith('demo-pack');
  });

  it('点 Switch 回调 onToggle(name, next)', () => {
    const o = ops();
    render(<PluginCard p={admin({ name: 'demo-pack', disabled: false })} comp={comp()} ops={o} />);
    fireEvent.click(screen.getByRole('switch'));
    expect(o.onToggle).toHaveBeenCalledWith('demo-pack', false);
  });

  it('启停防双击：togglingPluginName 命中该包时 Switch 禁用（core 之外的保护面）', () => {
    usePluginManagementStore.setState({ togglingPluginName: 'demo-pack' });
    render(<PluginCard p={admin({ name: 'demo-pack' })} comp={comp()} ops={ops()} />);
    expect((screen.getByRole('switch') as HTMLButtonElement).disabled).toBe(true);
  });

  it('缺凭证与目录漂移标签照旧呈现', () => {
    render(
      <PluginCard
        p={admin({ name: 'demo-pack', dir_present: false })}
        comp={comp({ requires_credentials: [{ type: 'ssh', satisfied: false }] })}
        ops={ops()}
      />,
    );
    expect(screen.getByText('目录漂移')).toBeTruthy();
    expect(screen.getByText('缺凭证 ssh')).toBeTruthy();
  });
});
