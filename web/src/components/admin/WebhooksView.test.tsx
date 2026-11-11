// WebhooksView 组件测试（jsdom，批次五百五十六 E）：告警路由编辑入口——
//  ① 打开编辑即回填全字段；② 保存提交**全字段**（整对象语义：少一个字段即被空值覆盖，
//     team_id/enabled 漏传=路由被改回全局/被停用）；③ 非 admin 的 team_id 不可改。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App as AntApp } from 'antd';

vi.mock('../../api/webhooks', async (orig) => {
  const actual = await orig<typeof import('../../api/webhooks')>();
  return {
    ...actual,
    listWebhookSources: vi.fn(async () => ({ items: [] })),
    listAlertRoutes: vi.fn(async () => ({ items: [] })),
    updateAlertRoute: vi.fn(async () => ({} as never)),
    createAlertRoute: vi.fn(async () => ({} as never)),
    setAlertRouteEnabled: vi.fn(async () => ({} as never)),
    deleteAlertRoute: vi.fn(async () => undefined),
  };
});

// 团队候选（useTeamInfos）走 api/teams：不 mock 会在 jsdom 里发真请求。
vi.mock('../../api/teams', async (orig) => {
  const actual = await orig<typeof import('../../api/teams')>();
  return {
    ...actual,
    listTeams: vi.fn(async () => ({ items: [] })),
    myTeams: vi.fn(async () => ({ slugs: [] })),
  };
});

// 角色可变（默认成员=非 admin）：编辑态的 team_id 对非 admin 禁用。
const authState = vi.hoisted(() => ({ role: 'user' as string }));
vi.mock('../../store/authStore', () => ({
  useAuthStore: (sel: (s: unknown) => unknown) => sel({ identity: 'tester', role: authState.role, refresh: () => {} }),
}));

import { WebhooksView } from './WebhooksView';
import { listAlertRoutes, updateAlertRoute } from '../../api/webhooks';
import type { AlertRouteView } from '../../types/api';

const ROUTE: AlertRouteView = {
  id: 3,
  name: '磁盘告警',
  severity: 'critical',
  source: 'node_exporter',
  labels: 'disk=high',
  chain: 'ops',
  team_id: '',
  enabled: true,
  origin: 'user',
  created_by: 'admin',
  created_at: '2026-11-11T00:00:00Z',
  updated_at: '2026-11-11T00:00:00Z',
};

const renderView = async () => {
  render(<AntApp><WebhooksView /></AntApp>);
  // 路由行出现 ⇒ 列表装载完成（编辑入口与路由行同生命周期）
  expect(await screen.findByRole('button', { name: /编辑/ })).toBeTruthy();
};

describe('WebhooksView 告警路由编辑（批次五百五十六 E）', () => {
  // antd 组件在 jsdom 下缺 matchMedia（仓内组件测试通用前置，见 EvalsView.test.tsx）。
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
    authState.role = 'user';
  });

  it('打开编辑回填全字段，保存提交全字段（含 team_id/enabled，不丢原值）', async () => {
    authState.role = 'admin';
    vi.mocked(listAlertRoutes).mockResolvedValue({ items: [ROUTE] });
    await renderView();

    fireEvent.click(screen.getByRole('button', { name: /编辑/ }));

    // 回填：被编辑行的现值逐字段进表单（整对象语义 ⇒ 表单必须是完整快照）。
    expect(await screen.findByDisplayValue('磁盘告警')).toBeTruthy();
    expect(screen.getByDisplayValue('critical')).toBeTruthy();
    expect(screen.getByDisplayValue('node_exporter')).toBeTruthy();
    expect(screen.getByDisplayValue('disk=high')).toBeTruthy();
    expect(screen.getByDisplayValue('ops')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /保存/ }));

    await waitFor(() => expect(vi.mocked(updateAlertRoute)).toHaveBeenCalledTimes(1));
    const [id, body] = vi.mocked(updateAlertRoute).mock.calls[0];
    expect(id).toBe(3);
    expect(body).toEqual({
      name: '磁盘告警',
      severity: 'critical',
      source: 'node_exporter',
      labels: 'disk=high',
      chain: 'ops',
      team_id: '',
      enabled: true,
    });
    // ⚠️ 核心判据：整对象语义 ⇒ 提交体必须含全部 7 个字段（少一个即被空值覆盖）。
    expect(body).toHaveProperty('team_id');
    expect(body).toHaveProperty('enabled', true);
    // id 走路径参数，不进 body。
    expect(body).not.toHaveProperty('id');
  });

  it('不改任何字段直接保存，提交体仍是该行的全字段原值（空 team_id 不被丢）', async () => {
    authState.role = 'admin';
    vi.mocked(listAlertRoutes).mockResolvedValue({ items: [ROUTE] });
    await renderView();

    fireEvent.click(screen.getByRole('button', { name: /编辑/ }));
    expect(await screen.findByDisplayValue('磁盘告警')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /保存/ }));

    await waitFor(() => expect(vi.mocked(updateAlertRoute)).toHaveBeenCalledTimes(1));
    const [, body] = vi.mocked(updateAlertRoute).mock.calls[0];
    // 一个字没改 ⇒ 提交体逐字段等于原行值（team_id='' 与 enabled=true 都不能丢）。
    expect(body.name).toBe('磁盘告警');
    expect(body.severity).toBe('critical');
    expect(body.source).toBe('node_exporter');
    expect(body.labels).toBe('disk=high');
    expect(body.chain).toBe('ops');
    expect(body).toHaveProperty('team_id', '');
    expect(body).toHaveProperty('enabled', true);
  });

  it('非 admin 的编辑态：team_id 禁用且提交原值（不给越权改归属的入口）', async () => {
    authState.role = 'user';
    const owned: AlertRouteView = { ...ROUTE, team_id: 'ops-team' };
    vi.mocked(listAlertRoutes).mockResolvedValue({ items: [owned] });
    await renderView();

    // 本队路由：成员可写（后端 EntryTeamWriteAllowed = 成员限本队）⇒ 入口不该被误禁。
    expect((screen.getByRole('button', { name: /编辑/ }) as HTMLButtonElement).disabled).toBe(false);

    fireEvent.click(screen.getByRole('button', { name: /编辑/ }));
    const dialog = await screen.findByRole('dialog');
    const teamBox = within(dialog).getByRole('combobox') as HTMLInputElement;
    expect(teamBox.disabled).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: /保存/ }));
    await waitFor(() => expect(vi.mocked(updateAlertRoute)).toHaveBeenCalledTimes(1));
    // 非 admin 不可改归属 ⇒ 提交原 team_id（空串也照传，空=全局）。
    expect(vi.mocked(updateAlertRoute).mock.calls[0][1]).toHaveProperty('team_id', 'ops-team');
  });

  // 入口可见面须与后端写权一致（批次五百五十六 E 审查实弹）：全局路由（team_id 空）
  // 对成员**可见**（读面 TeamRowVisible("") 恒真）但**不可写**（后端
  // EntryTeamWriteAllowed 拒空 team）⇒ 成员点「编辑」必吃 403 ⇒ 入口须禁用。
  it('非 admin 遇到全局路由：编辑入口禁用（点了也提交不了）', async () => {
    authState.role = 'user';
    vi.mocked(listAlertRoutes).mockResolvedValue({ items: [{ ...ROUTE, team_id: '' }] });
    await renderView();

    const editBtn = screen.getByRole('button', { name: /编辑/ }) as HTMLButtonElement;
    expect(editBtn.disabled).toBe(true);
    expect(editBtn.title).toBe('全局路由仅管理员可改');

    fireEvent.click(editBtn);
    expect(vi.mocked(updateAlertRoute)).not.toHaveBeenCalled();
  });

  it('admin 对全局路由照常可编辑（门控不误伤 admin）', async () => {
    authState.role = 'admin';
    vi.mocked(listAlertRoutes).mockResolvedValue({ items: [{ ...ROUTE, team_id: '' }] });
    await renderView();

    const editBtn = screen.getByRole('button', { name: /编辑/ }) as HTMLButtonElement;
    expect(editBtn.disabled).toBe(false);
  });
});
