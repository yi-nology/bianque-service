// @vitest-environment jsdom
// 历史报告按钮顶层判定回归（二百一十八）：旧过滤 (depth??0)===0 与引擎深度约定
// （1=顶层/2=子步、全仓无人建 depth 0）错位——按钮自一批五十 B 落地起从未显形
//（sess-1007-fqw8ks8r 实弹：两轮报告俱全却无入口）。改 parent_step_id 判定后：
// depth=1 的真实顶层报告环节必须显形。
import { afterEach, describe, expect, it, beforeEach } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { HistoryReportsButton } from './HistoryReportsButton';
import { useSessionStore } from '../../store/sessionStore';
import type { StepView } from '../../types/api';

function topStep(id: number, report: string): StepView {
  return {
    id,
    agent_slug: 'imports/docker-analyst',
    step_type: 'readonly',
    status: 'succeeded',
    error: '',
    report,
    parent_step_id: 0,
    seq: id,
    depth: 1,
    started_at: '',
    finished_at: '',
  };
}

describe('HistoryReportsButton 顶层判定', () => {
  beforeEach(() => {
    useSessionStore.setState({ steps: [] });
  });

  afterEach(() => cleanup());

  it('depth=1 顶层报告环节显形（引擎约定顶层=1；旧过滤恒假=死按钮）', () => {
    useSessionStore.setState({
      steps: [topStep(1, '{"conclusion":"a"}'), topStep(2, '{"conclusion":"b"}')],
    });
    render(
      <AntApp>
        <HistoryReportsButton />
      </AntApp>,
    );
    expect(screen.getByText('历史报告（2）')).toBeTruthy();
  });

  it('子环节（parent≠0）不算独立轮', () => {
    const child: StepView = { ...topStep(2, '{"conclusion":"c"}'), parent_step_id: 1, depth: 2 };
    useSessionStore.setState({
      steps: [topStep(1, '{"conclusion":"a"}'), child],
    });
    render(
      <AntApp>
        <HistoryReportsButton />
      </AntApp>,
    );
    expect(screen.queryByText(/历史报告/)).toBeNull();
  });

  it('单报告轮不显形（尾卡已覆盖）', () => {
    useSessionStore.setState({ steps: [topStep(1, '{"conclusion":"a"}')] });
    render(
      <AntApp>
        <HistoryReportsButton />
      </AntApp>,
    );
    expect(screen.queryByText(/历史报告/)).toBeNull();
  });

  it('抽屉：文案=「报告 N · 环节」；←/→ 切换（首份时上一份禁用）', async () => {
    useSessionStore.setState({
      steps: [topStep(1, '{"conclusion":"a"}'), topStep(2, '{"conclusion":"b"}')],
    });
    render(
      <AntApp>
        <HistoryReportsButton />
      </AntApp>,
    );
    fireEvent.click(screen.getByText('历史报告（2）'));
    expect(await screen.findByText('报告 1 · docker-analyst')).toBeTruthy();
    expect(screen.getByText('报告 2 · docker-analyst')).toBeTruthy();
    const prev = screen.getByRole('button', { name: '上一份报告' }) as HTMLButtonElement;
    const next = screen.getByRole('button', { name: '下一份报告' }) as HTMLButtonElement;
    expect(prev.disabled).toBe(true);
    fireEvent.keyDown(window, { key: 'ArrowRight' });
    expect(prev.disabled).toBe(false);
    expect(next.disabled).toBe(true);
  });
});
