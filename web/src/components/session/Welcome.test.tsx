// Welcome 欢迎台组件测试（jsdom）：场景建议卡渲染与点击直发（批次一百六十六）。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';

const { createSessionMock } = vi.hoisted(() => ({ createSessionMock: vi.fn() }));
vi.mock('../../api/sessions', () => ({ createSession: createSessionMock }));

import { Welcome, greetingOf } from './Welcome';

describe('greetingOf 分时问候词表（批次六百三十九，ZCode 分档对标）', () => {
  it('六档边界逐档钉住', () => {
    expect(greetingOf(5)).toBe('早上好');
    expect(greetingOf(8)).toBe('早上好');
    expect(greetingOf(9)).toBe('上午好');
    expect(greetingOf(11)).toBe('上午好');
    expect(greetingOf(12)).toBe('中午好');
    expect(greetingOf(13)).toBe('中午好');
    expect(greetingOf(14)).toBe('下午好');
    expect(greetingOf(17)).toBe('下午好');
    expect(greetingOf(18)).toBe('晚上好');
    expect(greetingOf(22)).toBe('晚上好');
    expect(greetingOf(23)).toBe('夜深了');
    expect(greetingOf(0)).toBe('夜深了');
    expect(greetingOf(4)).toBe('夜深了');
  });
  it('非法输入不抛（负数/越界）', () => {
    expect(greetingOf(-1)).toBe('夜深了');
    expect(greetingOf(24)).toBe('夜深了');
  });
});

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
