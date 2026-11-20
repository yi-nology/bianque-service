// ErrorPanel 判据（jsdom）：octop errorMessageBox 形态的三个决策点。
//
//  ① 各区（标题 / 正文 / debug 标签 / 操作区）按传入渲染；
//  ② **缺项不留空壳**——没 detail 就不出正文块、没 tags 就不出标签行、没 actions
//     就不出操作区（空框比没框更糟：看着像有内容其实没有）；
//  ③ 标签逐个渲染成 `key: value` 可读文本（分类信息不能只躺在错误文案里）；
//  ④ 复制完整诊断（批次六百三十九，ZCode ChatErrorBanner 对标）：detail 存在时出
//     「复制完整诊断」，组合 标题+tags+detail；无 detail 不出复制钮（缺项不留空壳）。
//  ⑤ 长 detail（>400 字）折叠 +「展开全文」，短 detail 不折叠。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render } from '@testing-library/react';
import { ErrorPanel, ErrorPanelActions } from './ErrorPanel';

const { copyTextMock } = vi.hoisted(() => ({ copyTextMock: vi.fn() }));
vi.mock('../../utils/clipboard', () => ({ copyText: copyTextMock }));

describe('ErrorPanel', () => {
  it('渲染标题 / 正文 / 标签 / 操作区', () => {
    const { container } = render(
      <ErrorPanel
        title="本会话以失败终态结束"
        detail="连接超时（10s）"
        tags={[
          { key: 'status', value: 'failed' },
          { key: 'case_id', value: '1002-c763xhzq' },
        ]}
        actions={<ErrorPanelActions onRetry={() => {}} retryLabel="定位失败环节" />}
      />,
    );
    expect(container.querySelector('.error-panel-title')?.textContent).toBe('本会话以失败终态结束');
    expect(container.querySelector('.error-panel-detail')?.textContent).toBe('连接超时（10s）');
    const tags = Array.from(container.querySelectorAll('.error-panel-tag')).map((t) => t.textContent);
    expect(tags).toEqual(['status: failed', 'case_id: 1002-c763xhzq']);
    expect(container.querySelector('.error-panel-actions')?.textContent).toContain('定位失败环节');
  });

  it('缺项不留空壳（无正文/无标签/无操作区各不渲染对应块）', () => {
    const { container } = render(<ErrorPanel title="出现错误" />);
    expect(container.querySelector('.error-panel-title')).not.toBeNull();
    expect(container.querySelector('.error-panel-detail')).toBeNull();
    expect(container.querySelector('.error-panel-tags')).toBeNull();
    expect(container.querySelector('.error-panel-actions')).toBeNull();
  });

  it('空标签数组不出标签行', () => {
    const { container } = render(<ErrorPanel title="出现错误" tags={[]} />);
    expect(container.querySelector('.error-panel-tags')).toBeNull();
  });

  it('复制完整诊断：组合标题+tags+detail 一键进剪贴板（ZCode ChatErrorBanner 对标）', async () => {
    const { container } = render(
      <ErrorPanel
        title="本会话以失败终态结束"
        detail="runner: 403 Unpurchased"
        tags={[{ key: 'status', value: 'failed' }]}
      />,
    );
    const btn = container.querySelector('.error-panel-head button');
    expect(btn).toBeTruthy();
    fireEvent.click(btn!);
    await Promise.resolve();
    expect(copyTextMock).toHaveBeenCalledTimes(1);
    const text = copyTextMock.mock.calls[0][0] as string;
    expect(text).toContain('本会话以失败终态结束');
    expect(text).toContain('status: failed');
    expect(text).toContain('runner: 403 Unpurchased');
  });

  it('无 detail 不出复制钮（缺项不留空壳）', () => {
    const { container } = render(<ErrorPanel title="出现错误" />);
    expect(container.querySelector('.error-panel-head button')).toBeNull();
  });

  it('长 detail（>400 字）折叠，展开全文后可收起', () => {
    const long = 'x'.repeat(500);
    const { container, getByText } = render(<ErrorPanel title="出现错误" detail={long} />);
    expect(container.textContent).toContain('展开全文');
    // 折叠态只是视觉截断（maxHeight），DOM 全文仍在——复制/检索不裁
    expect(container.textContent).toContain(long);
    fireEvent.click(getByText('展开全文'));
    expect(container.textContent).toContain('收起');
    fireEvent.click(getByText('收起'));
    expect(container.textContent).toContain('展开全文');
    // 还原后视觉截断回归（折叠态样式位）
    expect(container.querySelector('.error-panel-detail')?.getAttribute('style')).toContain('max-height');
  });
});
