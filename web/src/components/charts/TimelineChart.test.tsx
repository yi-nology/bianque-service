// TimelineChart 组件冒烟（jsdom）：事件行/时间列/状态角标/描述/无 antd 依赖。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { TimelineChart } from './TimelineChart';
import type { ChartSpecVM } from '../../types/domain';

const spec: Extract<ChartSpecVM, { kind: 'timeline' }> = {
  kind: 'timeline',
  title: '故障演进',
  events: [
    { time: '14:02', label: '网关 5xx 突增', status: 'down', desc: '错误率 0.1%→7%' },
    { time: '14:05', label: '上游超时', status: 'warn' },
    { label: '恢复', status: 'ok' },
  ],
};

afterEach(() => cleanup());

describe('TimelineChart', () => {
  it('逐事件渲染时间/标签/描述，状态角标出文案', () => {
    const { container } = render(<TimelineChart spec={spec} />);
    const text = container.textContent ?? '';
    expect(text).toContain('14:02');
    expect(text).toContain('网关 5xx 突增');
    expect(text).toContain('错误率 0.1%→7%');
    expect(text).toContain('异常'); // down 角标文案
    expect(text).toContain('警告');
    expect(text).toContain('正常');
    expect(text).toContain('恢复');
  });

  it('time/desc 缺席不炸：三事件仍全渲染', () => {
    const { container } = render(<TimelineChart spec={spec} />);
    expect(container.textContent).toContain('上游超时');
    // 无 status 的事件也能渲染（补一个未知态用例）
    const { container: c2 } = render(
      <TimelineChart spec={{ kind: 'timeline', title: '', events: [{ label: '仅标签' }] }} />,
    );
    expect(c2.textContent).toContain('仅标签');
  });
});
