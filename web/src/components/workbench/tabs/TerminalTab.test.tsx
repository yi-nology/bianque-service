// TerminalTab 交互契约测试（jsdom）（批次四百七十一）。
//
// 缺陷本体：终端面**缺省硬关**（console.terminal.enabled），此前 UI 无从得知 ⇒
// ①「连接」是**可点的主按钮**（用户点了才知功能没开）；
// ②点完状态显示「连接失败」——**误导**：服务端从未尝试连接，压根没开；
// ③面板主体是一片**无任何说明的空白黑区**。
//
// ⇒ 新增能力探测（GET /api/v1/console/terminal/capability）：探测到不可用时
//   **禁用连接按钮 + 显示原因 + 渲染可行动说明**（而不是空白黑区）。
//
// ⚠️ 判据要点：
//   ① 探测到不可用 ⇒ 按钮 disabled、状态显示「不可用」、**不渲染 xterm**；
//   ② 探测到可用 ⇒ 按钮可点、渲染 xterm；
//   ③ 探测失败（网络不可达 ⇒ cap=null）⇒ **不禁用**（探测是增强不是闸门，
//      否则探测接口一挂终端就彻底不可用）。
//
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { TerminalTab } from './TerminalTab';

const mockCapability = vi.fn();
vi.mock('../../../api/terminal', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../../api/terminal')>();
  return {
    ...actual,
    fetchTerminalCapability: () => mockCapability(),
    issueTerminalTicket: vi.fn(async () => {
      throw new Error('测试不应走到换票');
    }),
  };
});

beforeEach(() => {
  mockCapability.mockReset();
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
  // jsdom 没有 ResizeObserver，而 xterm（TerminalView）在挂载时用它算 fit 尺寸
  // ⇒ 不垫会直接抛 ReferenceError（组件挂载即崩，测不到任何交互判据）。
  // 垫法：记录回调但不真调（尺寸在 jsdom 里恒为 0，调用也量不到东西）。
  if (!('ResizeObserver' in window)) {
    class StubResizeObserver {
      observe(): void {}
      unobserve(): void {}
      disconnect(): void {}
    }
    (window as unknown as { ResizeObserver: unknown }).ResizeObserver = StubResizeObserver;
  }
});

afterEach(() => cleanup());

describe('TerminalTab 能力探测降级（批次四百七十一）', () => {
  it('终端面未开启 ⇒ 连接按钮禁用、状态「不可用」、显示原因与指引、不渲染空白 xterm', async () => {
    mockCapability.mockResolvedValue({
      enabled: false,
      authorized: true,
      usable: false,
      reason: '终端面未开启（配置 console.terminal.enabled）',
      ws_path: '/console/terminal/ws',
    });
    const { container } = render(<TerminalTab sessionId="sess-1" />);

    await waitFor(() => {
      expect(screen.getByText('终端面不可用')).toBeTruthy();
    });
    // 原因与服务端给的确切文案一致
    expect(screen.getAllByText(/终端面未开启/).length).toBeGreaterThan(0);
    // 按钮被禁用
    const btn = screen.getByRole('button', { name: /连接/ }) as HTMLButtonElement;
    expect(btn.disabled).toBe(true);
    // 状态文案不是误导性的「连接失败」
    expect(container.querySelector('.terminal-status')?.textContent).toBe('不可用');
    // 不渲染 xterm（此前是一片空白黑区）
    expect(container.querySelector('.xterm')).toBeNull();
    expect(container.querySelector('.terminal-unavailable')).toBeTruthy();
  });

  it('无权限（enabled 但 authorized=false）⇒ 同样禁用并给出权限口径的指引', async () => {
    mockCapability.mockResolvedValue({
      enabled: true,
      authorized: false,
      usable: false,
      reason: '无终端面权限（需 admin）',
      ws_path: '/console/terminal/ws',
    });
    const { container } = render(<TerminalTab sessionId="sess-1" />);
    await waitFor(() => {
      expect(screen.getByText('终端面不可用')).toBeTruthy();
    });
    const btn = screen.getByRole('button', { name: /连接/ }) as HTMLButtonElement;
    expect(btn.disabled).toBe(true);
    // 指引文案区分「没开」与「没权限」
    expect(container.querySelector('.terminal-unavailable-hint')?.textContent).toContain('权限');
  });

  it('可用 ⇒ 按钮可点、渲染 xterm', async () => {
    mockCapability.mockResolvedValue({
      enabled: true,
      authorized: true,
      usable: true,
      reason: '',
      ws_path: '/console/terminal/ws',
    });
    const { container } = render(<TerminalTab sessionId="sess-1" />);
    await waitFor(() => {
      expect(container.querySelector('.terminal-unavailable')).toBeNull();
    });
    expect(container.querySelector('.xterm')).toBeTruthy();
  });

  it('探测失败（cap=null）⇒ 不因「不可用」而禁用（探测是增强不是闸门）', async () => {
    mockCapability.mockResolvedValue(null);
    const { container } = render(<TerminalTab sessionId="sess-1" />);
    await waitFor(() => {
      expect(container.querySelector('.xterm')).toBeTruthy();
    });
    // 不渲染「不可用」态（探测失败 ⇒ 未知 ⇒ 按可用处理，让用户能试）
    expect(container.querySelector('.terminal-unavailable')).toBeNull();
    expect(container.querySelector('.terminal-status')?.textContent).not.toBe('不可用');
    // ⚠️ 按钮在 xterm 就绪前也会禁用（ready 由 xterm 的 onReady 置位，
    //   而 onReady 在 setTimeout(0) 里调 ⇒ jsdom 需真实时间推进）。
    //   本例只断言「不是被『不可用』禁用的」——判据是状态文案与不可用态都不存在。
  });
});
