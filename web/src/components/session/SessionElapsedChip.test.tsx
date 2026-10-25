// SessionElapsedChip 组件测试（jsdom，批次四百四十七）：耗时构成在**真实 store 形态**
// 下的渲染 —— 端到端耗时 + 审批等待分项。
//
// ⭐ 钉住的是「运维看到的是什么」：慢在审批时要**看得出来**（等待分项在位），
// 而没有时间数据时**不显 0**（避免「0 秒」的误导）。
// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

const T0 = Date.parse('2026-10-25T10:00:00Z');
const at = (offsetSec: number) => new Date(T0 + offsetSec * 1000).toISOString();

const state = {
  session: { session_id: 's1', status: 'succeeded' } as Record<string, unknown>,
  steps: [] as unknown[],
  approvals: {} as Record<string, unknown>,
};

vi.mock('../../store/sessionStore', () => ({
  useSessionStore: (sel: (s: unknown) => unknown) => sel(state),
}));

import { SessionElapsedChip } from './SessionElapsedChip';

describe('SessionElapsedChip', () => {
  afterEach(() => cleanup());

  it('有环节时间 ⇒ 显端到端耗时；审批等待单列', () => {
    state.steps = [{ started_at: at(0), finished_at: at(60) }];
    state.approvals = { a1: { session_id: 's1', created_at: at(10), decided_at: at(50) } };
    render(<SessionElapsedChip />);
    // 端到端 60s + 等待 40s（分项在位 ⇒ 慢在审批看得出来）。
    expect(screen.getByText(/耗时 1m00s/)).toBeTruthy();
    expect(screen.getByText(/等待 40s/)).toBeTruthy();
  });

  it('无时间数据 ⇒ 不渲染（不显「0 秒」）', () => {
    state.steps = [];
    state.approvals = {};
    const { container } = render(<SessionElapsedChip />);
    expect(container.textContent).toBe('');
  });
});
