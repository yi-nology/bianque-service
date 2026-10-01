// UserMessage 长消息折叠测试（jsdom）：短消息不折叠 / 长消息收起+底部渐隐+展开收起往返。
// jsdom 无布局引擎 scrollHeight 恒 0，桩成可控行高模拟两态。
// 附件芯片（批次八十三）：payload.attachments 渲染文件名+体积，点击走鉴权下载。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { UserMessage } from './UserMessage';
import { downloadFile } from '../../api/files';
import type { WireEvent } from '../../types/domain';

// api/files 整模块桩掉：下载不发真请求，humanSize 定长输出供断言（vi.mock 提升，导入即桩）。
vi.mock('../../api/files', () => ({
  downloadFile: vi.fn().mockResolvedValue(undefined),
  humanSize: (n: number) => `${n}B`,
}));

let mockScrollHeight = 0;

const ev = { occurred_at: '2026-09-26T10:00:00Z', session_id: 's-1' } as unknown as WireEvent;

const base = {
  queued: false,
  consumed: false,
  takeover: false,
  dropped: false,
  removed: false,
  ev,
};

describe('UserMessage 长消息折叠', () => {
  beforeAll(() => {
    Object.defineProperty(HTMLElement.prototype, 'scrollHeight', {
      configurable: true,
      get() {
        return mockScrollHeight;
      },
    });
  });

  afterEach(() => {
    cleanup();
    mockScrollHeight = 0;
  });

  it('短消息不折叠：无收起态也无展开钮', () => {
    mockScrollHeight = 50;
    render(<UserMessage text="看看磁盘" {...base} />);
    expect(document.querySelector('.user-msg-body.collapsed')).toBeNull();
    expect(screen.queryByText('展开全部')).toBeNull();
  });

  it('长消息默认收起：collapsed 类挂身+渐隐由 CSS 承载，展开/收起往返', () => {
    mockScrollHeight = 500;
    render(<UserMessage text={'很长的排查记录'.repeat(40)} {...base} />);
    const body = document.querySelector('.user-msg-body');
    expect(body).not.toBeNull();
    expect(body?.classList.contains('collapsed')).toBe(true);
    fireEvent.click(screen.getByText('展开全部'));
    expect(body?.classList.contains('collapsed')).toBe(false);
    fireEvent.click(screen.getByText('收起'));
    expect(body?.classList.contains('collapsed')).toBe(true);
  });

  it('目标续跑合成消息不挂折叠逻辑', () => {
    mockScrollHeight = 500;
    render(<UserMessage text="合成消息" goalContinuation={2} {...base} />);
    expect(document.querySelector('.user-msg-body')).toBeNull();
  });

  it('附件芯片（批次八十三）：渲染文件名+体积，点击走下载；无附件不渲染', async () => {
    const attEv = {
      occurred_at: '2026-09-26T10:00:00Z',
      session_id: 's-1',
      payload: {
        text: '带日志',
        attachments: [{ file_id: 'fid-1', filename: 'app.log', size: 2048, kind: 'text' }],
      },
    } as unknown as WireEvent;
    const { container } = render(<UserMessage text="带日志" {...base} ev={attEv} />);
    expect(screen.getByText('app.log')).not.toBeNull();
    expect(screen.getByText('2048B')).not.toBeNull();
    fireEvent.click(screen.getByText('app.log'));
    await waitFor(() => expect(downloadFile).toHaveBeenCalledWith('fid-1', 'app.log'));

    // 无附件（缺 payload）：不出现任何芯片
    cleanup();
    const { container: c2 } = render(<UserMessage text="普通消息" {...base} />);
    expect(c2.querySelectorAll('.ant-tag').length).toBe(0);
  });
});
