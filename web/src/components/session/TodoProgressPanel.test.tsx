// TodoProgressPanel 组件测试（jsdom）：todo_updated 驱动渲染、取最新事件、折叠交互、
// 非法载荷/空清单不渲染。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, beforeEach } from 'vitest';
import { act, cleanup, fireEvent, render } from '@testing-library/react';
import { TodoProgressPanel } from './TodoProgressPanel';
import { useSessionStore } from '../../store/sessionStore';
import type { WireEvent } from '../../types/domain';

function todoEv(id: number, todos: unknown[]): WireEvent {
  return { id, type: 'todo_updated', payload: { agent: 'a', todos, done: 0, total: todos.length } } as unknown as WireEvent;
}

const THREE = [
  { content: '采集内存证据', status: 'done' },
  { content: '定位根因', status: 'in_progress' },
  { content: '给出结论', status: 'pending' },
];

describe('TodoProgressPanel', () => {
  beforeEach(() => {
    useSessionStore.setState({ events: [], session: null });
  });
  afterEach(() => cleanup());

  it('无 todo_updated 事件不渲染', () => {
    useSessionStore.setState({
      events: [{ id: 1, type: 'text', payload: {} } as unknown as WireEvent],
    });
    const { container } = render(<TodoProgressPanel />);
    expect(container.querySelector('[aria-label="执行进程"]')).toBeNull();
  });

  it('按最新清单渲染进度与三态步骤', () => {
    useSessionStore.setState({ events: [todoEv(1, THREE)] });
    const { container } = render(<TodoProgressPanel />);
    const panel = container.querySelector('[aria-label="执行进程"]');
    expect(panel).toBeTruthy();
    expect(panel!.textContent).toContain('执行进程');
    expect(panel!.textContent).toContain('1/3');
    expect(panel!.textContent).toContain('采集内存证据');
    expect(panel!.textContent).toContain('定位根因');
    expect(panel!.textContent).toContain('给出结论');
    // 三态图标：完成 1 个勾、进行中 1 个箭头、待办 1 个空心圆
    expect(container.querySelectorAll('.anticon-check-circle')).toHaveLength(1);
    expect(container.querySelectorAll('.anticon-caret-right')).toHaveLength(1);
    expect(panel!.querySelectorAll('span[style]')).toBeTruthy();
  });

  it('取最新一条 todo_updated（清单全量替换覆盖）', () => {
    useSessionStore.setState({
      events: [todoEv(1, THREE), todoEv(2, [{ content: '收尾归档', status: 'in_progress' }])],
    });
    const { container } = render(<TodoProgressPanel />);
    const panel = container.querySelector('[aria-label="执行进程"]')!;
    expect(panel.textContent).toContain('0/1');
    expect(panel.textContent).toContain('收尾归档');
    expect(panel.textContent).not.toContain('采集内存证据');
  });

  it('载荷非法（todos 缺失/非数组）视同无清单', () => {
    useSessionStore.setState({
      events: [
        { id: 1, type: 'todo_updated', payload: { agent: 'a' } } as unknown as WireEvent,
        { id: 2, type: 'todo_updated', payload: { todos: 'nope' } } as unknown as WireEvent,
      ],
    });
    const { container } = render(<TodoProgressPanel />);
    expect(container.querySelector('[aria-label="执行进程"]')).toBeNull();
  });

  it('折叠交互：仅剩头部计数条，再点恢复', () => {
    useSessionStore.setState({ events: [todoEv(1, THREE)] });
    const { container } = render(<TodoProgressPanel />);
    const header = container.querySelector('[role="button"]')!;
    expect(container.querySelector('[aria-label="执行进程"]')!.textContent).toContain('采集内存证据');
    fireEvent.click(header);
    expect(container.querySelector('[aria-label="执行进程"]')!.textContent).not.toContain('采集内存证据');
    expect(container.querySelector('[aria-label="执行进程"]')!.textContent).toContain('1/3');
    fireEvent.click(header);
    expect(container.querySelector('[aria-label="执行进程"]')!.textContent).toContain('采集内存证据');
  });

  it('坏条目（空 content/缺字段）剔除后仍渲染其余', () => {
    useSessionStore.setState({
      events: [todoEv(1, [{ content: '', status: 'done' }, { status: 'done' }, { content: '有效项', status: 'pending' }])],
    });
    const { container } = render(<TodoProgressPanel />);
    const panel = container.querySelector('[aria-label="执行进程"]')!;
    expect(panel.textContent).toContain('0/1');
    expect(panel.textContent).toContain('有效项');
  });

  it('完成度进度条：宽度=完成占比，全绿收尾；折叠态保留', () => {
    useSessionStore.setState({ events: [todoEv(1, THREE)] });
    const { container } = render(<TodoProgressPanel />);
    const panel = container.querySelector('[aria-label="执行进程"]')!;
    const bar = panel.querySelector('div[aria-hidden] > div') as HTMLElement;
    expect(bar).toBeTruthy();
    expect(bar.style.width).toBe('33%');
    // 全部完成：宽度 100% 且切换完成色（中途 setState 需 act 触发同步刷帧）
    act(() => {
      useSessionStore.setState({
        events: [todoEv(2, THREE.map((t) => ({ ...t, status: 'done' })))],
      });
    });
    const bar2 = (container.querySelector('[aria-label="执行进程"]')!.querySelector('div[aria-hidden] > div')) as HTMLElement;
    expect(bar2.style.width).toBe('100%');
    expect(bar2.style.background).toBe('rgb(82, 196, 26)'); // #52c41a
    // 折叠：进度条仍在（折叠可读进度）
    fireEvent.click(container.querySelector('[role="button"]')!);
    expect(container.querySelector('[aria-label="执行进程"]')!.querySelector('div[aria-hidden] > div')).toBeTruthy();
  });

  // 批次一百三十四：新轮 user_input 后无 todo_updated → 旧清单标「沿用上轮」降透明；
  // 新轮有更新 → 不标。
  it('沿用上轮标注：user_input 后无 todo_updated 触发，新轮更新后解除', () => {
    const userInput = (id: number) => ({ id, type: 'user_input', payload: {} }) as unknown as WireEvent;
    useSessionStore.setState({ events: [todoEv(1, THREE), userInput(2)] });
    const { container } = render(<TodoProgressPanel />);
    let panel = container.querySelector('[aria-label="执行进程"]')!;
    expect(panel.textContent).toContain('沿用上轮');
    const body = panel.querySelector('div[style*="overflow-y"]') as HTMLElement;
    expect(body.style.opacity).toBe('0.55');
    // 新轮清单更新：标注解除、透明度复原
    act(() => {
      useSessionStore.setState({ events: [todoEv(1, THREE), userInput(2), todoEv(3, THREE)] });
    });
    panel = container.querySelector('[aria-label="执行进程"]')!;
    expect(panel.textContent).not.toContain('沿用上轮');
    expect((panel.querySelector('div[style*="overflow-y"]') as HTMLElement).style.opacity).toBe('1');
    // user_input 之前无任何 todo_updated：不渲染面板（无清单可沿用）
  });

  it('user_input 先于任何 todo_updated：无清单不渲染', () => {
    const userInput = (id: number) => ({ id, type: 'user_input', payload: {} }) as unknown as WireEvent;
    useSessionStore.setState({ events: [userInput(1), userInput(2)] });
    const { container } = render(<TodoProgressPanel />);
    expect(container.querySelector('[aria-label="执行进程"]')).toBeNull();
  });
});
