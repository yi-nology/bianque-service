// @vitest-environment jsdom
// ReportCard 沉淀入口（批次二百零三）：promotable 控制按钮显形，点击回调触发。
// 资格窄口径在服务端判定——本卡只管显形与转发。真组件渲染（懒 chunk 可解析，
// 同 LiveOutputStream.md.test 先例）；短文本 typewriter 即时收敛不悬挂断言。
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { ReportCard } from './ReportCard';

describe('ReportCard 沉淀为工作流按钮', () => {
  it('promotable=false 不渲染按钮', () => {
    const { container } = render(
      <AntApp>
        <ReportCard markdown="# 报告" animate={false} />
      </AntApp>,
    );
    expect(screen.queryByText('沉淀为工作流')).toBeNull();
    expect(container).toBeTruthy();
  });

  it('promotable=true 渲染且点击回调', () => {
    const onPromote = vi.fn();
    render(
      <AntApp>
        <ReportCard markdown="# 报告" animate={false} promotable onPromote={onPromote} />
      </AntApp>,
    );
    fireEvent.click(screen.getByText('沉淀为工作流'));
    expect(onPromote).toHaveBeenCalledTimes(1);
  });
});
