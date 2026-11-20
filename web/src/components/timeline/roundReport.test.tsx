// 历史轮结论卡（批次六百一十九）：「第一次结论不消失，只置灰+标记废弃」。
// 判据：superseded=true 时卡面仍在（raw 内容可读）+ 降级类名 + 已废弃标记；
// 最新一轮（superseded=false）不加任何废弃痕迹。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { toTimelineItem } from './timelineItems';
import type { TimelineItem } from '../../types/domain';

const item: TimelineItem = { kind: 'round-report', stepId: 7, raw: '**旧结论**：本机磁盘健康' };

describe('round-report 历史结论（批次六百一十九）', () => {
  afterEach(() => cleanup());

  it('已废弃：结论仍在 + 置灰类 + 废弃标记', () => {
    const p = toTimelineItem(item, [], [], false, { superseded: true });
    const { container } = render(<AntApp>{p.children}</AntApp>);
    expect(screen.getByText('本轮结论')).toBeTruthy();
    expect(screen.getByText('已废弃 · 已被后续对话取代')).toBeTruthy();
    expect(container.querySelector('.round-report-body--superseded')).not.toBeNull();
    // 结论正文没有被丢弃（Markdown 懒加载的 fallback 就是原文，同步可取）
    expect(container.textContent).toContain('本机磁盘健康');
  });

  it('最新结论：不降级、无废弃标记', () => {
    const p = toTimelineItem(item, [], [], false, { superseded: false });
    const { container } = render(<AntApp>{p.children}</AntApp>);
    expect(screen.queryByText('已废弃 · 已被后续对话取代')).toBeNull();
    expect(container.querySelector('.round-report-body--superseded')).toBeNull();
  });
});