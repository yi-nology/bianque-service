// ObservationFeed 观测流阅读面测试（jsdom）：输出视口收起/展开切换、思考气泡一行收起。
// jsdom 无布局（scrollHeight 恒 0 → tail 恒 true 无渐隐类），只断言类切换与展开态。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { ObservationFeed } from './ObservationFeed';
import type { ObservationVM } from '../../types/domain';

const longOutput = Array.from({ length: 60 }, (_, i) => `line-${i}`).join('\n');

const items: ObservationVM[] = [
  { type: 'tool-result', agent: '日志分析', tool: 'disk_usage', callId: 'c1', output: longOutput },
  { type: 'thought', agent: '日志分析', iteration: 1, text: '一条很短的思考' },
];

describe('观测输出视口', () => {
  afterEach(() => cleanup());

  it('tool-result 输出默认收进视口（.obs-output 无 open），可展开/收起', () => {
    const { container } = render(<ObservationFeed items={items} />);
    const box = container.querySelector('.obs-output');
    expect(box).not.toBeNull();
    expect(box?.classList.contains('open')).toBe(false);
    expect(screen.getByText('展开全文')).toBeTruthy();
    fireEvent.click(screen.getByText('展开全文'));
    expect(container.querySelector('.obs-output')?.classList.contains('open')).toBe(true);
    expect(screen.getByText('收起输出')).toBeTruthy();
    fireEvent.click(screen.getByText('收起输出'));
    expect(container.querySelector('.obs-output')?.classList.contains('open')).toBe(false);
  });

  it('上滚脱离底部挂渐隐类（.fade），贴底不挂', () => {
    const { container } = render(<ObservationFeed items={items} />);
    const box = container.querySelector('.obs-output') as HTMLElement;
    // jsdom 无布局：scrollHeight/clientHeight/scrollTop 全 0 → 差值 0 < 24 → tail=true 无渐隐
    expect(box.classList.contains('fade')).toBe(false);
    // 模拟用户上滚：桩 scroll 几何让差值超过阈值
    Object.defineProperty(box, 'scrollHeight', { configurable: true, value: 500 });
    Object.defineProperty(box, 'clientHeight', { configurable: true, value: 100 });
    Object.defineProperty(box, 'scrollTop', { configurable: true, value: 0 });
    fireEvent.scroll(box);
    expect(box.classList.contains('fade')).toBe(true);
    // 滚回底部：渐隐撤掉（尾部视图不需要遮）
    Object.defineProperty(box, 'scrollTop', { configurable: true, value: 400 });
    fireEvent.scroll(box);
    expect(box.classList.contains('fade')).toBe(false);
  });
});
