// TargetPendingCard 组件测试（批次一百三十八）：可点选选项注入/只读明示/非待确认态不渲染。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render } from '@testing-library/react';
import { TargetPendingCard } from './TargetPendingCard';
import * as sessionsApi from '../../api/sessions';

vi.mock('../../api/sessions', () => ({ injectInput: vi.fn(() => Promise.resolve()) }));

const OPTS = [
  { label: '本机' },
  { label: '远程主机' },
  { label: 'K8s 集群「staging」' },
];

describe('TargetPendingCard', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('非待确认态/无选项不渲染', () => {
    const { container } = render(<TargetPendingCard session={{ session_id: 's1' }} />);
    expect(container.querySelector('[aria-label="目标待确认"]')).toBeNull();
    const { container: c2 } = render(
      <TargetPendingCard session={{ session_id: 's1', target_pending: true, pending_question: 'q' }} />,
    );
    expect(c2.querySelector('[aria-label="目标待确认"]')).toBeNull();
  });

  it('待确认态渲染问题与选项按钮，点击注入对应回复文本', () => {
    const { container, getByText } = render(
      <TargetPendingCard
        session={{ session_id: 's1', target_pending: true, pending_question: '这次要诊断的目标是什么？', pending_options: JSON.stringify(OPTS) }}
      />,
    );
    expect(container.querySelector('[aria-label="目标待确认"]')).toBeTruthy();
    expect(container.textContent).toContain('这次要诊断的目标是什么？');
    fireEvent.click(getByText('K8s 集群「staging」'));
    expect(sessionsApi.injectInput).toHaveBeenCalledWith('s1', 'K8s 集群「staging」');
  });

  it('hint 次级文案渲染（批次三百三十），点击仍回传裸 label', () => {
    const opts = [
      { label: 'cluster-b', hint: '研发 · 192.0.2.107 · main_v4' },
      { label: '106' },
    ];
    const { container, getByText } = render(
      <TargetPendingCard
        session={{ session_id: 's1', target_pending: true, pending_question: '要诊断哪个集群？', pending_options: JSON.stringify(opts) }}
      />,
    );
    expect(container.textContent).toContain('研发 · 192.0.2.107 · main_v4');
    fireEvent.click(getByText('cluster-b'));
    expect(sessionsApi.injectInput).toHaveBeenCalledWith('s1', 'cluster-b'); // 消解语义只认裸 label
  });

  it('只读变体：选项仅文本明示，不可点选注入', () => {
    const { container } = render(
      <TargetPendingCard
        session={{ session_id: 's1', target_pending: true, pending_options: JSON.stringify(OPTS) }}
        readonly
      />,
    );
    expect(container.textContent).toContain('分享页为只读回放');
    expect(container.textContent).toContain('本机 / 远程主机 / K8s 集群「staging」');
    expect(container.querySelectorAll('button')).toHaveLength(0); // 只读无按钮可点
    expect(sessionsApi.injectInput).not.toHaveBeenCalled();
  });
});
