// @vitest-environment jsdom
// 建会话弹窗「主机预检」入口单测（批次五百五十六 D）。
// 四个判据：
// ① 三态措辞**互斥**：available=false → 中性前缀「探测未完成」（reason 原文透传）；
//    available && !reachable → 「不可达」；available && reachable → 「可达（xxms）」。
// ② 措辞断言**只锚定组件自身给出的结论段**：reason 是后端原文，**可能自身含「不可达」**
//    等字样（工具调用失败时透传的底层错误文本），故不做整页 /不可达/ 否定断言——
//    那样断言会把「后端原文带该词」误判成前端措辞回潮。
// ③ 预检**不改创建语义**：主机名既不进问题描述、也不进 createSession 的 host 参数
//    （本弹窗故意不传 host，目标由意图路由决定或系统反问）。
// ④ 预检入口 **admin-only**：后端 PermProbeExecute 只授予 RoleAdmin，非 admin 点必 403。
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';

vi.mock('../../api/hosts', () => ({
  probeHost: vi.fn(async () => ({ available: true, local: false, reachable: true, reason: '', latency_ms: 12 })),
}));
vi.mock('../../api/sessions', () => ({
  createSession: vi.fn(async () => ({ session_id: 's1', case_id: 'c1' })),
}));

import { CreateSessionModal } from './CreateSessionModal';
import { probeHost } from '../../api/hosts';
import { useAuthStore } from '../../store/authStore';

const probeMock = vi.mocked(probeHost);

function mount() {
  return render(
    <AntApp>
      <CreateSessionModal open onClose={() => {}} onCreated={() => {}} />
    </AntApp>,
  );
}

// 填主机名并点「预检」。主机输入框独立于表单（不进 Form），placeholder 含「主机」。
async function runProbeWith(host: string) {
  const input = await screen.findByPlaceholderText(/主机/);
  fireEvent.change(input, { target: { value: host } });
  fireEvent.click(screen.getByRole('button', { name: /预检/ }));
}

beforeAll(() => {
  // antd 响应式观察器在 jsdom 无 matchMedia（仓内组件测试通用垫法，同 SkillsView.test）。
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  // 角色复位：预检入口 admin-only，角色残留会污染下一个用例的可见性判据。
  useAuthStore.setState({ role: 'anonymous' });
});

describe('CreateSessionModal 主机预检（批次五百五十六 D）', () => {
  it('available=false：显示中性措辞「探测未完成」并带 reason 原文，结论不以「不可达」开头', async () => {
    // reason 原文**自身含「不可达」**（后端工具调用失败时透传的底层错误文本）——
    // 正因如此，措辞判据必须落在组件自身结论段上，而非整页否定断言。
    const reason = '探测调用失败: dial tcp 10.0.0.1:22: 主机不可达';
    probeMock.mockResolvedValue({
      available: false,
      local: false,
      reachable: false,
      reason,
      latency_ms: 0,
    });
    useAuthStore.setState({ role: 'admin' });
    mount();
    await runProbeWith('10.0.0.1');

    const line = await screen.findByText(/探测未完成/);
    // reason 原文原样透传。
    expect(line.textContent).toContain(reason);
    // 组件自身给出的结论前缀是中性措辞（后端 reason 有四类成因，前端不替它归因）。
    expect(line.textContent).toMatch(/^探测未完成/);
    expect(line.textContent?.startsWith('不可达')).toBe(false);
  });

  it('available=true && reachable=false：显示「不可达」并带 reason 原文', async () => {
    probeMock.mockResolvedValue({
      available: true,
      local: false,
      reachable: false,
      reason: 'ssh: connect to host 10.0.0.1 port 22: Connection refused',
      latency_ms: 0,
    });
    useAuthStore.setState({ role: 'admin' });
    mount();
    await runProbeWith('10.0.0.1');

    const line = await screen.findByText(/^不可达/);
    expect(line.textContent).toContain('ssh: connect to host 10.0.0.1 port 22: Connection refused');
    // 本态不该再冒出「探测未完成」（那会把平台侧成因说成探测没做成）。
    expect(screen.queryByText(/探测未完成/)).toBeNull();
  });

  it('available=true && reachable=true：显示「可达（xxms）」，本机补「，本机」', async () => {
    probeMock.mockResolvedValue({
      available: true,
      local: true,
      reachable: true,
      reason: '',
      latency_ms: 12,
    });
    useAuthStore.setState({ role: 'admin' });
    mount();
    await runProbeWith('10.0.0.1');

    const line = await screen.findByText(/^可达/);
    expect(line.textContent).toContain('12ms');
    expect(line.textContent).toContain('本机');
    // 通了就别再说「不可达」。
    expect(line.textContent?.startsWith('不可达')).toBe(false);
  });

  it('预检不改变创建语义：主机名不进问题描述，probeHost 收到 trim 后的主机名', async () => {
    probeMock.mockResolvedValue({
      available: true,
      local: false,
      reachable: true,
      reason: '',
      latency_ms: 12,
    });
    useAuthStore.setState({ role: 'admin' });
    mount();
    await runProbeWith('  10.0.0.1  ');

    await waitFor(() => expect(probeMock).toHaveBeenCalledWith('10.0.0.1'));
    // 问题描述框的值不含主机名（主机只喂预检端点，不进会话创建语义）。
    const desc = screen.getByPlaceholderText(/^例：web-3/) as HTMLTextAreaElement;
    expect(desc.value).not.toContain('10.0.0.1');
    expect(desc.value).toBe('');
  });

  it('非 admin 不给「主机预检」入口（后端 PermProbeExecute 仅 admin，点了必 403）', () => {
    for (const role of ['anonymous', 'user'] as const) {
      useAuthStore.setState({ role });
      const { unmount } = mount();
      // 非空锚点：弹窗本身渲染正常（描述框在）——否则「查不到预检按钮」会因
      // 整页没渲染而假绿（断言写反的用例照样绿）。
      expect(screen.getByPlaceholderText(/^例：web-3/)).toBeTruthy();
      expect(screen.queryByRole('button', { name: /预检/ })).toBeNull();
      expect(screen.queryByPlaceholderText(/主机/)).toBeNull();
      unmount();
    }
  });

  it('admin 可见「主机预检」入口（门控不得写反成永远不渲染）', () => {
    useAuthStore.setState({ role: 'admin' });
    mount();
    expect(screen.getByRole('button', { name: /预检/ })).toBeTruthy();
    expect(screen.getByPlaceholderText(/主机/)).toBeTruthy();
  });
});
