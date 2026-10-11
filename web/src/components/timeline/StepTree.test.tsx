// StepTree 子树折叠测试（jsdom）：默认态（运行/失败展开、全成收起摘要）、点击切换、
// 用户交互跨重挂载保持（模块级 Map 真源）。subtreeStats 纯函数同源断言。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { StepTree, subtreeStats } from './StepTree';
import type { StepTreeVM } from '../../types/domain';

function step(id: number, over: Partial<StepTreeVM['node']['step']> = {}): StepTreeVM['node']['step'] {
  return {
    id,
    session_id: 's1', step_index: id, step_type: 'agent', agent_slug: `workflow/a${id}`,
    status: 'succeeded', created_at: '', updated_at: '',
    ...over,
  } as StepTreeVM['node']['step'];
}

function leaf(id: number, over: Partial<StepTreeVM['node']['step']> = {}): StepTreeVM {
  return { node: { step: step(id, over), running: false, observations: [] }, children: [] };
}

function node(id: number, children: StepTreeVM[], over: Partial<StepTreeVM['node']['step']> = {}): StepTreeVM {
  return { node: { step: step(id, over), running: false, observations: [] }, children };
}

const doneTree = node(1, [
  leaf(2, { started_at: '2026-09-28T10:00:00Z', finished_at: '2026-09-28T10:00:20Z' }),
  leaf(3, { started_at: '2026-09-28T10:00:05Z', finished_at: '2026-09-28T10:00:30Z' }),
]);

const failedTree = node(10, [
  leaf(11, { status: 'failed' }),
  leaf(12),
]);

describe('subtreeStats 子树统计', () => {
  it('全成子树：无失败无运行 + 跨度耗时=最早起至最晚止', () => {
    const st = subtreeStats(doneTree);
    expect(st).toMatchObject({ total: 2, failed: 0, running: false });
    expect(st.span).toBe('30.0s');
  });
  it('含失败子树：failed 计数', () => {
    expect(subtreeStats(failedTree).failed).toBe(1);
  });
});

describe('StepTree 子树折叠', () => {
  afterEach(() => cleanup());

  it('全部完成的子树默认收起：摘要行（2 个子环节 · 耗时），子卡不渲染', () => {
    render(<AntApp><StepTree roots={[doneTree]} /></AntApp>);
    expect(screen.getByText(/2 个子环节/)).toBeTruthy();
    expect(screen.queryByText('workflow/a2')).toBeNull();
  });

  it('点击摘要展开子卡；再点收起', () => {
    render(<AntApp><StepTree roots={[doneTree]} /></AntApp>);
    fireEvent.click(screen.getByText(/2 个子环节/));
    expect(screen.getByTitle('workflow/a2')).toBeTruthy();
    fireEvent.click(screen.getByText(/子环节（2）/));
    expect(screen.queryByText('workflow/a2')).toBeNull();
  });

  it('含失败子树默认展开（失败链条直达不藏进摘要）', () => {
    render(<AntApp><StepTree roots={[failedTree]} /></AntApp>);
    expect(screen.getByTitle('workflow/a11')).toBeTruthy();
  });
});

// 并行组标题回填：流式的 step-group（专家会诊/巡检采集）在树里只剩 children，
// 不回填这层语义就丢了——树看不出这批是并行会诊还是串行三步。
describe('StepTree 并行组标题', () => {
  afterEach(() => cleanup());
  const groupOf = (id: number) => (id === 2 || id === 3 ? '专家会诊' : undefined);

  it('收起态摘要带组名（组员≥2）', () => {
    render(<AntApp><StepTree roots={[doneTree]} groupTitleOf={groupOf} /></AntApp>);
    expect(screen.getByText('专家会诊 · 2 个子环节')).toBeTruthy();
  });

  it('展开态子树顶出组标题条与并行计数', () => {
    render(<AntApp><StepTree roots={[failedTree]} groupTitleOf={(id) => (id === 11 || id === 12 ? '巡检采集' : undefined)} /></AntApp>);
    expect(screen.getByText('巡检采集')).toBeTruthy();
    expect(screen.getByText('2 个并行环节')).toBeTruthy();
  });

  it('组员不足 2（父环节另有组外子步骤）不打组标', () => {
    render(<AntApp><StepTree roots={[doneTree]} groupTitleOf={(id) => (id === 2 ? '专家会诊' : undefined)} /></AntApp>);
    expect(screen.getByText(/2 个子环节/)).toBeTruthy();
    expect(screen.queryByText('专家会诊 · 2 个子环节')).toBeNull();
  });
});
