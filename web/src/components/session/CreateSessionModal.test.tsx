// @vitest-environment jsdom
// 建会话弹窗「主机预检」入口单测（批次五百五十六 D）。
// 三个判据：
// ① 三态措辞**互斥**：探测面未就绪（平台没配探测面）≠ 不可达（机器连不上）——
//    available=false 时页面不得出现「不可达」字样（否则把平台配置问题误报成主机故障）。
// ② 不可达态必须带 reason 原文（用户据此判断是端口/认证/网络哪一类）。
// ③ 预检**不改创建语义**：主机名既不进问题描述、也不进 createSession 的 host 参数
//    （本弹窗故意不传 host，目标由意图路由决定或系统反问）。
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
});

describe('CreateSessionModal 主机预检（批次五百五十六 D）', () => {
  it('available=false：显示「探测面未就绪」，页面不出现「不可达」字样', async () => {
    probeMock.mockResolvedValue({
      available: false,
      local: false,
      reachable: false,
      reason: 'ask-ops 未启用，probe_host 工具未注册',
      latency_ms: 0,
    });
    mount();
    await runProbeWith('10.0.0.1');

    const line = await screen.findByText(/探测面未就绪/);
    expect(line.textContent).toContain('ask-ops 未启用，probe_host 工具未注册');
    // 平台没配探测面 ≠ 机器不可达：措辞必须互斥，不能出现「不可达」。
    expect(screen.queryByText(/不可达/)).toBeNull();
    // 组件自身给出的结论不以「不可达」开头（判据落在组件措辞上，而非仅靠数据）。
    expect(screen.queryByText(/^不可达/)).toBeNull();
  });

  it('available=true && reachable=false：显示「不可达」并带 reason 原文', async () => {
    probeMock.mockResolvedValue({
      available: true,
      local: false,
      reachable: false,
      reason: 'ssh: connect to host 10.0.0.1 port 22: Connection refused',
      latency_ms: 0,
    });
    mount();
    await runProbeWith('10.0.0.1');

    const line = await screen.findByText(/不可达/);
    expect(line.textContent).toContain('ssh: connect to host 10.0.0.1 port 22: Connection refused');
    // 本态不该再冒出「探测面未就绪」（那会反过来说平台没配探测面）。
    expect(screen.queryByText(/探测面未就绪/)).toBeNull();
  });

  it('预检不改变创建语义：主机名不进问题描述，probeHost 收到 trim 后的主机名', async () => {
    probeMock.mockResolvedValue({
      available: true,
      local: false,
      reachable: true,
      reason: '',
      latency_ms: 12,
    });
    mount();
    await runProbeWith('  10.0.0.1  ');

    await waitFor(() => expect(probeMock).toHaveBeenCalledWith('10.0.0.1'));
    // 问题描述框的值不含主机名（主机只喂预检端点，不进会话创建语义）。
    const desc = screen.getByPlaceholderText(/^例：web-3/) as HTMLTextAreaElement;
    expect(desc.value).not.toContain('10.0.0.1');
    expect(desc.value).toBe('');
  });
});
