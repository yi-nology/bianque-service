// @vitest-environment jsdom
// ReportCard 沉淀入口（批次二百零三）：promotable 控制按钮显形，点击回调触发。
// 资格窄口径在服务端判定——本卡只管显形与转发。真组件渲染（懒 chunk 可解析，
// 同 LiveOutputStream.md.test 先例）；短文本 typewriter 即时收敛不悬挂断言。
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { ReportCard } from './ReportCard';

describe('ReportCard 关键图表折叠（批次623/628）', () => {
  const charts = [{
    kind: 'bar', title: '磁盘分布', unit: '%',
    series: [{ name: '/data', points: [{ label: '/data', v: 45 }] }],
  }] as never;

  it('≤2 张默认展开；点击标题收起图表、再点恢复', () => {
    render(
      <AntApp>
        <ReportCard markdown="# 报告" animate={false} charts={charts} />
      </AntApp>,
    );
    const toggle = screen.getByRole('button', { name: /关键图表（1/ });
    expect(screen.getByText('磁盘分布')).toBeTruthy();
    fireEvent.click(toggle);
    expect(screen.queryByText('磁盘分布')).toBeNull();
    fireEvent.click(toggle);
    expect(screen.getByText('磁盘分布')).toBeTruthy();
  });

  it('>2 张默认收起（结论/证据先读），点击展开', () => {
    const many = Array.from({ length: 3 }, (_, i) => ({
      kind: 'bar', title: `图 ${i + 1}`, unit: '%',
      series: [{ name: 's', points: [{ label: 'a', v: 10 + i }] }],
    })) as never;
    render(
      <AntApp>
        <ReportCard markdown="# 报告" animate={false} charts={many} />
      </AntApp>,
    );
    expect(screen.queryByText('图 1')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /关键图表（3/ }));
    expect(screen.getByText('图 1')).toBeTruthy();
  });
});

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
