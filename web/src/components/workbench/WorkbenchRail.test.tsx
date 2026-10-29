// 浮动能力栏判据（批次四百六十，spec docs/CONSOLE_WORKBENCH_DESIGN.md §12）。
//
// 判据面：
//   · 四个能力各自**一步直达**（终端/工作区/改动落停靠面板对应 tab；轨迹开抽屉）；
//   · 改动角标与轨迹**同源**（sessionStore.events 的改写类工具调用计数）；
//   · 条件不满足时置灰禁用（无会话 ⇒ 轨迹不可用）。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { WorkbenchRail } from './WorkbenchRail';
import { useWorkbenchStore } from '../../store/workbenchStore';
import { useSessionStore } from '../../store/sessionStore';
import type { WireEvent } from '../../types/domain';

function toolCall(id: number, tool: string): WireEvent {
  return { id, type: 'tool_call', payload: { tool } } as unknown as WireEvent;
}

describe('WorkbenchRail', () => {
  beforeEach(() => {
    localStorage.clear();
    useWorkbenchStore.setState({
      open: false,
      mode: 'right',
      size: 280,
      activeTab: 'workspace',
      openedTabs: ['workspace'],
      trajectoryOpen: false,
    });
    useSessionStore.setState({ events: [], session: null });
  });
  afterEach(() => cleanup());

  it('渲染四个能力入口', () => {
    render(<WorkbenchRail sessionId="s1" />);
    for (const label of ['终端', '工作区', '改动', '运行轨迹']) {
      expect(screen.getByLabelText(label)).toBeTruthy();
    }
  });

  it('点「终端」一步直达：打开停靠面板并落到终端 tab', () => {
    render(<WorkbenchRail sessionId="s1" />);
    fireEvent.click(screen.getByLabelText('终端'));
    const s = useWorkbenchStore.getState();
    expect(s.open).toBe(true);
    expect(s.activeTab).toBe('terminal');
    expect(s.openedTabs).toContain('terminal');
    // 轨迹**不进**侧栏：点终端不会把 trajectory 塞进 tab 集合。
    expect(s.openedTabs).not.toContain('trajectory');
  });

  it('点「工作区」/「改动」各自落到对应 tab', () => {
    render(<WorkbenchRail sessionId="s1" />);
    fireEvent.click(screen.getByLabelText('改动'));
    expect(useWorkbenchStore.getState().activeTab).toBe('changes');
    fireEvent.click(screen.getByLabelText('工作区'));
    expect(useWorkbenchStore.getState().activeTab).toBe('workspace');
  });

  it('点「运行轨迹」开独立抽屉（不动停靠面板）', () => {
    render(<WorkbenchRail sessionId="s1" />);
    fireEvent.click(screen.getByLabelText('运行轨迹'));
    const s = useWorkbenchStore.getState();
    expect(s.trajectoryOpen).toBe(true);
    // 抽屉是叠加层：停靠面板的开关状态与 tab 集合**不受影响**。
    expect(s.open).toBe(false);
    expect(s.openedTabs).toEqual(['workspace']);
  });

  it('改动角标取自事件流（与轨迹同源），改写文件系统的调用才计数', () => {
    useSessionStore.setState({
      events: [
        toolCall(1, 'terminal-assistant.file_manager'),
        toolCall(2, 'terminal-assistant.file_manager'),
        toolCall(3, 'k8s.get_pods'),
      ],
    });
    const { container } = render(<WorkbenchRail sessionId="s1" />);
    const badge = container.querySelector('.workbench-rail-badge');
    expect(badge?.textContent).toBe('2');
  });

  it('没有改写类调用时不显示角标', () => {
    useSessionStore.setState({ events: [toolCall(1, 'k8s.get_pods')] });
    const { container } = render(<WorkbenchRail sessionId="s1" />);
    expect(container.querySelector('.workbench-rail-badge')).toBeNull();
  });

  it('无会话时「运行轨迹」置灰禁用，其余入口仍可用', () => {
    render(<WorkbenchRail sessionId="" />);
    const traj = screen.getByLabelText('运行轨迹') as HTMLButtonElement;
    expect(traj.disabled).toBe(true);
    const term = screen.getByLabelText('终端') as HTMLButtonElement;
    expect(term.disabled).toBe(false);
  });
});
