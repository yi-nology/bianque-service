// @vitest-environment jsdom
// 报告卡 **渲染层减负**判据（批次四百零五）：React.memo 生效 ⇒ props 未变时不重渲染。
//
// # 为什么这条要钉
//
// 时间线每 100ms（流式节流）全量重建一次（见 utils/timeline/perf.test.ts 的装配基准）。
// 若报告卡每次都重渲染，**markdown 会被反复解析与重排**——长报告是整条时间线里最重的
// 一块 ⇒ 长会话流式期间明显卡顿。
//
// ⇒ 性能属性也得有判据：否则哪天有人把 memo 去掉（或给某个回调加上不稳定依赖），
// 没有任何测试会红，只剩下「感觉有点卡」这种无法定位的体感回归。
//
// # 测法
//
// 数**叶子组件的渲染次数**（mock 掉 ./Markdown 记数）——比断言「memo 存在」更贴近
// 真实指标：用户感知的是重渲染次数，不是组件类型。
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';

let markdownRenders = 0;
vi.mock('./Markdown', () => ({
  default: (props: { text?: string }) => {
    markdownRenders += 1;
    return <div data-testid="md">{props.text}</div>;
  },
}));

import { ReportCard } from './ReportCard';

afterEach(() => cleanup());

describe('ReportCard 渲染层减负', () => {
  it('props 未变时不重渲染（memo 生效 ⇒ markdown 不被反复解析）', async () => {
    markdownRenders = 0;
    const props = { markdown: '# 报告正文', animate: false };
    const { rerender } = render(
      <AntApp>
        <ReportCard {...props} />
      </AntApp>,
    );
    // Markdown 是懒 chunk ⇒ 首帧未必已渲染 ⇒ 等它出现再计数
    await screen.findByTestId('md');
    const afterMount = markdownRenders;
    expect(afterMount).toBeGreaterThan(0);

    // 同 props 重渲（父级重建时间线的常态）⇒ 子树不应重渲染
    rerender(
      <AntApp>
        <ReportCard {...props} />
      </AntApp>,
    );
    expect(markdownRenders).toBe(afterMount);
  });

  it('props 变了就该重渲染（memo 不能把内容变化也挡掉）', async () => {
    markdownRenders = 0;
    const { rerender } = render(
      <AntApp>
        <ReportCard markdown="# 报告正文" animate={false} />
      </AntApp>,
    );
    await screen.findByTestId('md');
    const before = markdownRenders;
    rerender(
      <AntApp>
        <ReportCard markdown="# 报告正文（已改）" animate={false} />
      </AntApp>,
    );
    expect(markdownRenders).toBeGreaterThan(before);
  });
});
