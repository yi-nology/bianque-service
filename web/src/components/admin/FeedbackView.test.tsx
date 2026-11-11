// FeedbackView 组件测试（jsdom，批次五百五十六 C）：反馈列表页——
//  ① 列出反馈条目（类型 Tag + 备注 + 提交者 + 时间）；
//  ② **未知 kind 不许崩**（后端 kind 是 string 不是联合类型 ⇒ 原样显示）；
//  ③ 路由注册钉住 adminOnly（后端 PermFeedbackRead 门）+ 副标题；
//  ④ 空态写「暂无反馈」。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';

vi.mock('../../api/feedback', async (orig) => {
  const actual = await orig<typeof import('../../api/feedback')>();
  return {
    ...actual,
    listFeedback: vi.fn(async () => ({ items: [] })),
  };
});

// 设置页壳在 admin 角色下会拉治理配置（不 mock 会在 jsdom 里发真请求）。
vi.mock('../../api/settings', async (orig) => {
  const actual = await orig<typeof import('../../api/settings')>();
  return {
    ...actual,
    getGovernanceSettings: vi.fn(async () => ({ overridden_fields: [] }) as never),
  };
});

import { FeedbackView } from './FeedbackView';
import { listFeedback } from '../../api/feedback';
import type { FeedbackItemView } from '../../api/feedback';
import { ROUTES, VIEW_SUBTITLES } from '../../routes';
import { SettingsView } from '../settings/SettingsView';
import { useAuthStore } from '../../store/authStore';

const item = (over: Partial<FeedbackItemView> = {}): FeedbackItemView => ({
  id: 1,
  session_id: 'sess-1',
  case_id: 'C-1',
  creator: 'admin',
  kind: 'issue',
  comment: '命令写错了',
  report: '## 报告',
  created_at: '2026-01-01T00:00:00+08:00',
  ...over,
});

const renderView = () =>
  render(
    <AntApp>
      <FeedbackView />
    </AntApp>,
  );

describe('FeedbackView 反馈列表页（批次五百五十六 C）', () => {
  // antd 组件在 jsdom 下缺 matchMedia（仓内组件测试通用前置）。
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
    window.location.hash = '';
    useAuthStore.setState({ role: 'anonymous', identity: 'anon' });
  });

  it('列出反馈条目：类型 Tag + 备注 + 提交者 + 时间', async () => {
    vi.mocked(listFeedback).mockResolvedValue({ items: [item()] });
    renderView();
    expect(await screen.findByText('命令写错了')).toBeTruthy();
    expect(screen.getByText('有问题')).toBeTruthy();
    expect(screen.getByText('admin')).toBeTruthy();
    expect(screen.getByText('2026-01-01 00:00')).toBeTruthy();
    expect(screen.getByText('sess-1')).toBeTruthy();
    // 案例号（后端回填的 case_id）也要在列上——按案例溯源用。
    expect(screen.getByText('C-1')).toBeTruthy();
    // 上限提示（诚实面）：后端 limit 缺省 50 ⇒ 不写这句会被读成「全部」。
    expect(screen.getByText(/仅显示最近 50 条/)).toBeTruthy();
  });

  it('未知 kind 不崩：原样显示 kind（不假装认识它）', async () => {
    vi.mocked(listFeedback).mockResolvedValue({ items: [item({ kind: 'weird-kind' })] });
    renderView();
    expect(await screen.findByText('weird-kind')).toBeTruthy();
    // 未知 kind 不得被兜底文案吞掉（那等于假装认识它）。
    expect(screen.queryByText('有问题')).toBeNull();
  });

  it('路由注册：adminOnly 门控 + 副标题（后端 PermFeedbackRead 门）', () => {
    const r = ROUTES.find((x) => x.key === 'feedback');
    expect(r).toBeTruthy();
    expect(r && 'adminOnly' in r ? r.adminOnly : false).toBe(true);
    expect(VIEW_SUBTITLES.feedback).toBeTruthy();
  });

  // 接线用例：设置组资产页的真实渲染面在 SettingsView 的 ASSET_PANES（App.tsx 的
  // VIEW_PANES 只是 Record 穷尽性槽位，不承担渲染）⇒ 只注册路由而漏接线，
  // 点「设置→管理→反馈」会落到基础表单列（反馈页不出现）⇒ 这里钉住真出口。
  it('设置页「管理→反馈」能打开反馈页（资产段接线在位，不是空壳）', async () => {
    vi.mocked(listFeedback).mockResolvedValue({ items: [item()] });
    useAuthStore.setState({ role: 'admin', identity: 'tester' });
    window.location.hash = '#/settings?tab=feedback';
    render(
      <AntApp>
        <SettingsView />
      </AntApp>,
    );
    expect(await screen.findByText('命令写错了')).toBeTruthy();
  });

  it('空态写「暂无反馈」（不写 antd 默认的「暂无数据」）', async () => {
    vi.mocked(listFeedback).mockResolvedValue({ items: [] });
    renderView();
    expect(await screen.findByText('暂无反馈')).toBeTruthy();
  });
});
