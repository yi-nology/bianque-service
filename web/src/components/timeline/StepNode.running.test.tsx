// StepNode 思考可见（批次六百一十九）：运行中自动展开「执行过程」——对话进行时
// 思考/工具调用是主阅读面，不该默认收在折叠面板里；进入终态自动收起；用户手动
// 开合优先（手动操作后状态跃迁不再改写）。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { StepNode } from './StepNode';
import type { StepNodeVM } from '../../types/domain';

function node(status: 'running' | 'succeeded'): StepNodeVM {
  return {
    step: {
      id: 1, session_id: 's1', step_index: 1, step_type: 'agent', agent_slug: 'workflow/a1',
      status, created_at: '', updated_at: '',
    } as unknown as StepNodeVM['step'],
    running: status === 'running',
    observations: [{ type: 'thought', agent: 'workflow/a1', text: '正在分析磁盘使用情况' }],
  };
}

const activePanels = (c: HTMLElement) => c.querySelectorAll('.ant-collapse-item-active').length;

describe('StepNode 思考可见（批次六百一十九）', () => {
  afterEach(() => cleanup());

  it('运行中自动展开执行过程：思考文本直接可见', () => {
    const { container } = render(<AntApp><StepNode node={node('running')} /></AntApp>);
    expect(activePanels(container)).toBe(1);
    expect(screen.getByText(/执行过程（1）/)).toBeTruthy();
    expect(screen.getByText('正在分析磁盘使用情况')).toBeTruthy();
  });

  it('挂载即终态：执行过程保持收起（不无差别展开历史步骤）', () => {
    const { container } = render(<AntApp><StepNode node={node('succeeded')} /></AntApp>);
    expect(activePanels(container)).toBe(0);
  });

  it('运行 → 终态自动收起', () => {
    const { container, rerender } = render(<AntApp><StepNode node={node('running')} /></AntApp>);
    expect(activePanels(container)).toBe(1);
    rerender(<AntApp><StepNode node={node('succeeded')} /></AntApp>);
    expect(activePanels(container)).toBe(0);
  });
});