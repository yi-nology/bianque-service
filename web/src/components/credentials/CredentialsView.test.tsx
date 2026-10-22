// CredentialsView 组件测试（jsdom）：mock API 层，验证**重物化（resync）入口**——
// admin 可见 / 非 admin 不可见（后端 requireAdmin 强制），点击后调端点并**如实展示
// 逐 server 的 staged/skipped**（判据在生产者，界面不自行推断哪个生效了）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { useAuthStore } from '../../store/authStore';
import { CredentialsView } from './CredentialsView';

vi.mock('../../api/credentials', async (orig) => {
  const actual = await orig<typeof import('../../api/credentials')>();
  return {
    ...actual,
    listCredentials: vi.fn(async () => ({ credentials: [credFixture] })),
    listCredentialTypes: vi.fn(async () => ({ types: [typeFixture] })),
    listAudit: vi.fn(async () => ({ items: [] })),
    resyncCredentials: vi.fn(async () => resyncFixture),
  };
});

import { resyncCredentials } from '../../api/credentials';
import type { CredentialTypeView, CredentialView } from '../../types/api';

const credFixture: CredentialView = {
  name: 'prod-gitlab',
  type: 'ssh',
  enabled: true,
  masked: { user: 'gitlab' },
  labels: [],
  last_test_at: '',
  last_test_ok: false,
  has_last_test: false,
  last_test_reason: '',
  created_at: '2026-10-01T10:00:00+08:00',
  updated_at: '2026-10-02T10:00:00+08:00',
  staged_servers: ['git'],
  used_by_packs: [],
  scope: 'global',
  team_id: '',
  creator: 'admin',
};

const typeFixture: CredentialTypeView = {
  name: 'ssh',
  title: 'SSH 凭证',
  maturity: 'stable',
  fields: [],
  testable: true,
  category: 'hosts',
};

const resyncFixture = {
  servers: [
    { server: 'git', refs: ['prod-gitlab'], staged: ['prod-gitlab'], skipped: [] },
    { server: 'k8s', refs: ['prod-kube'], staged: [], skipped: ['prod-kube(路径绑定型需进程重启)'] },
  ],
};

function renderView() {
  return render(
    <AntApp>
      <CredentialsView />
    </AntApp>,
  );
}

describe('CredentialsView 重物化入口', () => {
  // **异步断言必须显式给窗口**：findBy* 的默认超时是 1s，而全量并发跑时
  // 首屏渲染 + 异步取数会超过它——机器一负载就红，且红的文件每次不同
  // （AGENTS.md「全量并发负载假红」+ §8.12.5 的 3s 窗口做法）。
  // **红的是断言的等待窗口，不是代码**。
  const T = { timeout: 3000 };

  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => {
    cleanup();
    useAuthStore.setState({ role: 'anonymous', identity: 'anon' });
  });

  it('admin 可见「重物化」按钮，点击后调端点并逐 server 展示生效/未生效', async () => {
    useAuthStore.setState({ role: 'admin', identity: 'tester' });
    renderView();
    // 用正则而非全等：antd 图标自带 aria-label（sync），按钮的可访问名是「sync 重物化」。
    // **正反两处必须用同一个正则**——若否定用例用全等名，它在「按钮本来就不该出现」与
    // 「名字压根对不上」两种情况下都通过 = 假绿（本仓 AGENTS.md「断言写反的用例照样绿」）。
    const btn = await screen.findByRole('button', { name: /重物化/ }, T);
    fireEvent.click(btn);
    expect(resyncCredentials).toHaveBeenCalled();
    // 结果弹窗：逐 server 如实转述后端返回（不自行推断）
    expect(await screen.findByText('重物化结果', undefined, T)).toBeTruthy();
    expect(await screen.findByText('git', undefined, T)).toBeTruthy();
    expect(await screen.findByText('k8s', undefined, T)).toBeTruthy();
    expect(await screen.findByText('prod-kube(路径绑定型需进程重启)', undefined, T)).toBeTruthy();
  });

  it('非 admin 不给「重物化」入口（后端 admin-only，前端不给点出 403 的机会）', async () => {
    useAuthStore.setState({ role: 'user', identity: 'someone' });
    renderView();
    // 页面正常加载（凭证卡可见），但重物化入口不出现
    expect(await screen.findByText('prod-gitlab', undefined, T)).toBeTruthy();
    expect(screen.queryByRole('button', { name: /重物化/ })).toBeNull();
  });

  it('页面级生效口径：ssh 类保存即生效（不要求先点「重物化」）', async () => {
    // 钉住**语义**而非文案：写操作已各自 restage 过，ssh 类消费端每次建连重读 →
    // 保存即生效。此前控制台写「点『重物化』免重启」，等于把一次**不必做**的额外
    // 操作说成必经步骤（误导），本用例防它回潮。
    useAuthStore.setState({ role: 'admin', identity: 'tester' });
    renderView();
    const alert = await screen.findByText(/保存即生效/, undefined, T);
    expect(alert.textContent).toContain('无需重启');
    expect(alert.textContent).toContain('需重启 MCP server');
  });
});
