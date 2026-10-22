// ErrorPanel 判据（jsdom）：octop errorMessageBox 形态的三个决策点。
//
//  ① 各区（标题 / 正文 / debug 标签 / 操作区）按传入渲染；
//  ② **缺项不留空壳**——没 detail 就不出正文块、没 tags 就不出标签行、没 actions
//     就不出操作区（空框比没框更糟：看着像有内容其实没有）；
//  ③ 标签逐个渲染成 `key: value` 可读文本（分类信息不能只躺在错误文案里）。
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import { ErrorPanel, ErrorPanelActions } from './ErrorPanel';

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
});
