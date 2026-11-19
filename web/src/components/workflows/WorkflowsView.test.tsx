// 工作流统一页冒烟（批次一百七十二建，一百七十四扩运行 Tab）：三 Tab 渲染 + tab 事实源
// =hash ?tab= + 切页写 hash。
// @vitest-environment jsdom
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, fireEvent } from '@testing-library/react';

vi.mock('../../api/chains', () => ({
  listChains: vi.fn().mockResolvedValue({ chains: [] }),
  getChainAlertRoutes: vi.fn().mockResolvedValue({ routes: [] }),
  getChainRuns: vi.fn().mockResolvedValue({ runs: [] }),
  // ChainsView 挂载时会取「停用包引用体检」面（批次四百六十八新增的 API）；
  // mock 漏了这个导出 ⇒ vi.mock 的模块缺导出 ⇒ 渲染期直接抛错（本文件 4 个用例全红）。
  listStaleChainImpacts: vi.fn().mockResolvedValue({ impacts: [] }),
  setChainEnabled: vi.fn(),
  deleteChain: vi.fn(),
  runChain: vi.fn(),
}));
vi.mock('../../api/automations', () => ({
  listAutomations: vi.fn().mockResolvedValue({ automations: [] }),
  listAutomationRuns: vi.fn().mockResolvedValue({ runs: [] }),
}));

import { WorkflowsView } from './WorkflowsView';
import { usePageHeaderStore } from '../../store/pageHeaderStore';

const flush = () => new Promise((r) => setTimeout(r, 0));

// Tab 切换器已上移到**页面标题行**（octop PageShell 的 pathTabs 槽）⇒ 视图自身不再
// 渲染它，改为发布到标题行槽。测试要把发布出来的那份挂出来再点——
// 断言意图不变（切 Tab 写 hash + 换 Tab 体），只是「点谁」变了。
function mountHeaderActions() {
  const actions = usePageHeaderStore.getState().actions;
  if (!actions) throw new Error('视图未向标题行发布 Tab 切换器');
  render(<>{actions}</>);
}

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

  it('Tab 切换器发布到页面标题行槽（octop pathTabs 槽——桌面页头右侧）', async () => {
    render(<WorkflowsView />);
    await flush();
    expect(usePageHeaderStore.getState().actions).toBeTruthy();
  });

  it('切「定时任务」写 hash ?tab=schedules 并挂载定时任务 Tab 体', async () => {
    render(<WorkflowsView />);
    await flush();
    mountHeaderActions();
    fireEvent.click(screen.getByText('定时任务'));
    await flush();
    expect(window.location.hash).toBe('#/workflows?tab=schedules');
    expect(await screen.findByText('新建定时任务')).toBeTruthy();
    expect(screen.queryByText('新建工作流')).toBeNull();
  });

  it('切「运行」写 hash ?tab=runs 并挂载统一运行视图（批次一百七十四）', async () => {
    render(<WorkflowsView />);
    await flush();
    mountHeaderActions();
    fireEvent.click(screen.getByText('运行记录'));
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

// ── 批616：Tab 切换脏守卫（编辑中切 Tab 弹放弃确认；dirty 走 automationEditDirtyStore）──
import { App as AntApp } from 'antd';
import { useAutomationEditDirty } from '../../store/automationEditDirtyStore';

describe('WorkflowsView 批616 Tab 脏守卫', () => {
  it('编辑中（脏）切 Tab 弹放弃确认，未确认不写 hash；确认后放行', async () => {
    useAutomationEditDirty.getState().setDirty(true);
    render(<AntApp><WorkflowsView /></AntApp>);
    await flush();
    mountHeaderActions();
    fireEvent.click(screen.getByText('定时任务'));
    await flush();
    // 未确认：hash 未变 + 确认弹窗在
    expect(window.location.hash).toBe('#/workflows');
    const ok = document.querySelector('.ant-modal-confirm .ant-btn-primary') as HTMLElement;
    expect(ok).toBeTruthy();
    fireEvent.click(ok);
    await flush();
    // 确认放弃：放行切 Tab
    expect(window.location.hash).toBe('#/workflows?tab=schedules');
    useAutomationEditDirty.getState().setDirty(false);
  });

  it('未脏切 Tab 直接放行（不弹确认）', async () => {
    useAutomationEditDirty.getState().setDirty(false);
    render(<AntApp><WorkflowsView /></AntApp>);
    await flush();
    mountHeaderActions();
    fireEvent.click(screen.getByText('定时任务'));
    await flush();
    expect(window.location.hash).toBe('#/workflows?tab=schedules');
    expect(document.querySelector('.ant-modal-confirm')).toBeNull();
  });
});
