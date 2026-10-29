// 工作台停靠面板判据（批次四百五十五；批次四百六十增补：keep-alive 硬约束）。
//
// ⭐ **keep-alive 是硬约束，不是优化**：关闭面板若卸载终端组件 ⇒ WebSocket 断开
// ⇒ 服务端 `defer m.Close(sessionID)` ⇒ **杀 PTY 进程** ⇒ 正在跑的命令被打断、
// scrollback 丢失、再开是全新 shell。
//
// 判据面（打在**真正被读取的量**上）：
//   · 「从未打开过」⇒ 面板**不挂载**（首屏不背 xterm 实例开销）；
//   · 「打开过再关闭」⇒ 面板**仍在 DOM 里**（display:none），只是被隐藏；
//   · 浮动能力栏**不在**被隐藏的槽里 ⇒ 关闭面板后入口仍然可达。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, render, screen } from '@testing-library/react';
import { useWorkbenchStore } from '../../store/workbenchStore';

// 三个 tab 组件都拉真依赖（终端面板会实例化 xterm）⇒ 这里只测停靠面板的
// **结构与生命周期**，子面板一律替身。
vi.mock('./tabs/TerminalTab', () => ({
  TerminalTab: () => <div data-testid="terminal-tab" />,
}));
vi.mock('./tabs/WorkspaceTab', () => ({
  WorkspaceTab: () => <div data-testid="workspace-tab" />,
}));
vi.mock('./tabs/ChangesTab', () => ({
  ChangesTab: () => <div data-testid="changes-tab" />,
}));

import { WorkbenchDock } from './WorkbenchDock';

describe('WorkbenchDock keep-alive', () => {
  beforeEach(() => {
    localStorage.clear();
    useWorkbenchStore.setState({
      open: false,
      mode: 'right',
      size: 420,
      activeTab: 'terminal',
      openedTabs: ['terminal'],
      trajectoryOpen: false,
    });
  });
  afterEach(() => cleanup());

  it('从未打开过：面板不挂载（首屏不背 xterm 开销）', () => {
    const { container } = render(
      <WorkbenchDock sessionId="s1">
        <div data-testid="main">对话</div>
      </WorkbenchDock>,
    );
    expect(screen.getByTestId('main')).toBeTruthy();
    expect(screen.queryByTestId('terminal-tab')).toBeNull();
    expect(container.querySelector('.workbench-dock-slot')).toBeNull();
  });

  it('打开过再关闭：面板仍在 DOM 里（只是 display:none），不卸载', () => {
    const { container } = render(
      <WorkbenchDock sessionId="s1">
        <div data-testid="main">对话</div>
      </WorkbenchDock>,
    );

    act(() => {
      useWorkbenchStore.getState().setOpen(true);
    });
    expect(screen.getByTestId('terminal-tab')).toBeTruthy();
    const slot = container.querySelector('.workbench-dock-slot') as HTMLElement;
    expect(slot.style.display).toBe('contents');

    // ⭐ 关键断言：关闭后子面板**仍在**（卸载 = 终端 WS 断 = 服务端杀 PTY）。
    act(() => {
      useWorkbenchStore.getState().setOpen(false);
    });
    expect(screen.queryByTestId('terminal-tab')).toBeTruthy();
    expect(slot.style.display).toBe('none');
  });

  it('浮动能力栏在停靠面板的隐藏槽之外 ⇒ 关闭面板后入口仍可达', () => {
    const { container } = render(
      <WorkbenchDock sessionId="s1">
        <div data-testid="main">对话</div>
      </WorkbenchDock>,
    );
    act(() => {
      useWorkbenchStore.getState().setOpen(true);
    });
    act(() => {
      useWorkbenchStore.getState().setOpen(false);
    });
    const rail = container.querySelector('.workbench-rail');
    const slot = container.querySelector('.workbench-dock-slot');
    expect(rail).toBeTruthy();
    expect(slot?.contains(rail as Node)).toBe(false);
    // 关闭态下能力栏本身可见（不被 display:none 连带隐藏）。
    expect((rail as HTMLElement).closest('[style*="display: none"]')).toBeNull();
  });

  // ── 批次四百六十一：浮窗态 ──

  it('浮窗态：渲染为浮窗卡片，且没有边缘拖拽把手', () => {
    const { container } = render(
      <WorkbenchDock sessionId="s1">
        <div data-testid="main">对话</div>
      </WorkbenchDock>,
    );
    act(() => {
      useWorkbenchStore.getState().setOpen(true);
      useWorkbenchStore.getState().setMode('popup');
    });
    expect(container.querySelector('.workbench-popup')).toBeTruthy();
    // 浮窗用右下角把手缩放，**不是**边缘拖拽条 ⇒ 边缘把手不该出现。
    expect(container.querySelector('.workbench-handle')).toBeNull();
    expect(container.querySelector('.workbench-popup-resize')).toBeTruthy();
    // 子面板仍挂在浮窗里（切模式不 remount）。
    expect(screen.getByTestId('terminal-tab')).toBeTruthy();
  });

  it('浮窗态下关闭面板仍是「隐藏不卸载」', () => {
    const { container } = render(
      <WorkbenchDock sessionId="s1">
        <div data-testid="main">对话</div>
      </WorkbenchDock>,
    );
    act(() => {
      useWorkbenchStore.getState().setOpen(true);
      useWorkbenchStore.getState().setMode('popup');
    });
    act(() => {
      useWorkbenchStore.getState().setOpen(false);
    });
    expect(screen.queryByTestId('terminal-tab')).toBeTruthy();
    const slot = container.querySelector('.workbench-dock-slot') as HTMLElement;
    expect(slot.style.display).toBe('none');
  });
});
