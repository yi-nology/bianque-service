// 思维流空态文案随会话状态（D3 回归钉，2026-11-12 实弹）：**终态**会话显示
//「等待专家开始推理」是进行时语义错位——终态=没有思考流记录，如实说；在途保留等待文案。
// fallback（引擎编排等待屏）优先级不变：注入时 Empty 不得出现。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { ThoughtStream } from './ThoughtStream';
import { useSessionStore } from '../../store/sessionStore';
import type { SessionView } from '../../types/api';

function setSession(status: string) {
  useSessionStore.setState({
    session: { status } as SessionView,
    events: [], steps: [], deltas: {}, thinkSpans: {},
  });
}

describe('ThoughtStream 空态文案随会话状态（D3 回归钉）', () => {
  beforeEach(() => setSession('running'));
  afterEach(() => cleanup());

  it('终态会话（succeeded）+ 无思考流 ⇒ 如实说「本会话无思考流记录」', () => {
    setSession('succeeded');
    render(<ThoughtStream />);
    expect(screen.getByText('本会话无思考流记录')).toBeTruthy();
    expect(screen.queryByText('暂无思考流：等待专家开始推理')).toBeNull();
  });

  it('在途会话（running）+ 无思考流 ⇒ 保留「等待专家开始推理」', () => {
    setSession('running');
    render(<ThoughtStream />);
    expect(screen.getByText('暂无思考流：等待专家开始推理')).toBeTruthy();
    expect(screen.queryByText('本会话无思考流记录')).toBeNull();
  });

  it('终态但详情未载入（session=null，status 未知）⇒ 不断言终态，保守用等待文案', () => {
    useSessionStore.setState({ session: null, events: [], steps: [], deltas: {}, thinkSpans: {} });
    render(<ThoughtStream />);
    expect(screen.getByText('暂无思考流：等待专家开始推理')).toBeTruthy();
  });

  it('fallback（编排等待屏）注入时优先：Empty 文案不得出现', () => {
    setSession('succeeded');
    render(<ThoughtStream fallback={<div>引擎编排中</div>} />);
    expect(screen.getByText('引擎编排中')).toBeTruthy();
    expect(screen.queryByText('本会话无思考流记录')).toBeNull();
    expect(screen.queryByText('暂无思考流：等待专家开始推理')).toBeNull();
  });
});
