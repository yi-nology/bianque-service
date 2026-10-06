// Welcome 欢迎台组件测试（jsdom）：场景建议卡渲染与点击直发（批次一百六十六）。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';

const { createSessionMock } = vi.hoisted(() => ({ createSessionMock: vi.fn() }));
vi.mock('../../api/sessions', () => ({ createSession: createSessionMock }));

import { Welcome } from './Welcome';

function mount() {
  return render(
    <AntApp>
      <Welcome onCreated={vi.fn()} onAdvanced={() => {}} />
    </AntApp>,
  );
}

describe('Welcome 场景建议卡', () => {
  beforeEach(() => createSessionMock.mockReset());
  afterEach(() => cleanup());

  it('渲染四张场景建议卡', () => {
    const { container } = mount();
    expect(container.querySelectorAll('.ant-prompts-item').length).toBe(4);
  });

  it('点击建议卡即以样例描述直发建会话', async () => {
    createSessionMock.mockResolvedValue({ session_id: 's9' });
    const onCreated = vi.fn();
    const { container } = render(
      <AntApp>
        <Welcome onCreated={onCreated} onAdvanced={() => {}} />
      </AntApp>,
    );
    const items = container.querySelectorAll('.ant-prompts-item');
    fireEvent.click(items[0]);
    await waitFor(() =>
      expect(createSessionMock).toHaveBeenCalledWith('web-01 负载飙到 8，接口大量超时，帮忙排查', '', ''),
    );
    await waitFor(() => expect(onCreated).toHaveBeenCalledWith('s9'));
  });

  it('创建进行中重复点击不重复发起', async () => {
    let release!: (v: { session_id: string }) => void;
    createSessionMock.mockReturnValue(
      new Promise<{ session_id: string }>((r) => {
        release = r;
      }),
    );
    const { container } = mount();
    const items = container.querySelectorAll('.ant-prompts-item');
    fireEvent.click(items[1]);
    fireEvent.click(items[2]);
    await waitFor(() => expect(createSessionMock).toHaveBeenCalledTimes(1));
    release({ session_id: 's1' });
  });
});
