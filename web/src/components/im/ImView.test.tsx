// ImView 组件测试（jsdom）：mock API 层——通道状态卡/绑定表渲染、回环面板按通道
// 有无显隐、注入校验提示。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { ImView } from './ImView';

vi.mock('../../api/im', () => ({
  listImChannels: vi.fn(async () => ({ items: channelsFixture })),
  listImBindings: vi.fn(async () => ({ items: bindingsFixture })),
  loopbackInject: vi.fn(async () => undefined),
  listLoopbackOutbox: vi.fn(async () => ({ items: [{ subject: 'u1', chat_type: 'p2p', text: '回执文本', at: '2026-09-30T10:00:00+08:00' }] })),
}));

import { listImChannels } from '../../api/im';
import type { ImChannelStatusView, ImBindingItemView } from '../../api/im';

const channelsFixture: ImChannelStatusView[] = [
  { id: 'loopback', kind: 'loopback', running: true, entry: 'incident', host: 'localhost', expert: '', enabled: true, fixed: true, group_routing: '', credential_ref: '', source: '', error: '', team_id: '' },
  { id: 'lark-1', kind: 'lark', running: false, entry: 'incident', host: 'h1', expert: 'platform/ask-ops', enabled: true, fixed: false, credential_ref: 'lk1', source: 'user', group_routing: '', error: '', team_id: '' },
];
const bindingsFixture: ImBindingItemView[] = [
  { id: 1, bind_key: 'loopback:im-user-1:p2p', session_id: 'sess-1', creator: 'im:loopback', updated_at: '2026-09-30T10:00:00+08:00', chat_id: '', sender_id: '', routing_mode: '' },
];

function renderView() {
  return render(
    <AntApp>
      <ImView />
    </AntApp>,
  );
}

describe('ImView', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('通道状态卡（运行徽标+人话 kind）与绑定表渲染', async () => {
    renderView();
    expect(await screen.findByText('loopback · 回环（调试）')).toBeTruthy();
    expect(screen.getByText('lark-1 · 飞书')).toBeTruthy();
    expect(screen.getByText('运行中')).toBeTruthy();
    expect(screen.getByText('sess-1')).toBeTruthy();
    expect(screen.getByText('loopback:im-user-1:p2p'.split(':').slice(1).join(':'))).toBeTruthy();
  });

  it('回环通道在场时展示调试面板与回执', async () => {
    renderView();
    expect(await screen.findByText('回环调试（模拟 IM 发言 → 诊断 → 回执）')).toBeTruthy();
    expect(screen.getByText('回执文本')).toBeTruthy();
    expect(screen.getByText('注 入')).toBeTruthy();
  });

  it('无通道时给出配置指引', async () => {
    vi.mocked(listImChannels).mockResolvedValueOnce({ items: [] });
    renderView();
    expect(await screen.findByText('未配置通道')).toBeTruthy();
    expect(screen.getByText(/BQ_IM_LOOPBACK=1/)).toBeTruthy();
  });
});
