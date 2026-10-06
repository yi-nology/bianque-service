// 工作流统一页冒烟（批次一百七十二建，一百七十四扩运行 Tab）：三 Tab 渲染 + tab 事实源
// =hash ?tab= + 切页写 hash。
// @vitest-environment jsdom
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, fireEvent } from '@testing-library/react';

vi.mock('../../api/chains', () => ({
  listChains: vi.fn().mockResolvedValue({ chains: [] }),
  getChainAlertRoutes: vi.fn().mockResolvedValue({ routes: [] }),
  getChainRuns: vi.fn().mockResolvedValue({ runs: [] }),
  setChainEnabled: vi.fn(),
  deleteChain: vi.fn(),
  runChain: vi.fn(),
}));
vi.mock('../../api/automations', () => ({
  listAutomations: vi.fn().mockResolvedValue({ automations: [] }),
  listAutomationRuns: vi.fn().mockResolvedValue({ runs: [] }),
}));

import { WorkflowsView } from './WorkflowsView';

const flush = () => new Promise((r) => setTimeout(r, 0));

beforeEach(() => {
  // antd 响应式观察器在 jsdom 缺 matchMedia（同 SettingsView.test 垫法）
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
  window.location.hash = '#/workflows';
});

afterEach(() => {
  cleanup();
  window.location.hash = '';
});

describe('WorkflowsView', () => {
  it('缺省渲染工作流 Tab（flows）', async () => {
    render(<WorkflowsView />);
    await flush();
    expect(screen.getByText('新建工作流')).toBeTruthy();
    expect(screen.queryByText('新建定时任务')).toBeNull();
  });

  it('切「定时任务」写 hash ?tab=schedules 并挂载定时任务 Tab 体', async () => {
    render(<WorkflowsView />);
    await flush();
    fireEvent.click(screen.getByText('定时任务'));
    await flush();
    expect(window.location.hash).toBe('#/workflows?tab=schedules');
    expect(await screen.findByText('新建定时任务')).toBeTruthy();
    expect(screen.queryByText('新建工作流')).toBeNull();
  });

  it('切「运行」写 hash ?tab=runs 并挂载统一运行视图（批次一百七十四）', async () => {
    render(<WorkflowsView />);
    await flush();
    fireEvent.click(screen.getByText('运行'));
    expect(window.location.hash).toBe('#/workflows?tab=runs');
    await flush();
    // 提示文案是长句且匹配器会连父元素命中——直接断言文档文本
    expect(document.body.textContent).toContain('全部工作流的运行');
    expect(document.body.textContent).not.toContain('新建工作流');
  });

  it('hash 带 ?tab=schedules 深链直达定时任务 Tab', async () => {
    window.location.hash = '#/workflows?tab=schedules';
    render(<WorkflowsView />);
    await flush();
    expect(screen.getByText('新建定时任务')).toBeTruthy();
  });
});
