// 统一运行视图冒烟（批次一百七十四）：全局运行主表带所属工作流 slug 列；定时触发簿记
// 段仅在有异常拍（skipped/failed）时显形。
// @vitest-environment jsdom
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';

vi.mock('../../api/chains', () => ({
  getChainRuns: vi.fn().mockResolvedValue({
    runs: [
      {
        session_id: 'sess-1', case_id: 'c1', status: 'failed', title: 'IO 排查', host: 'web-1',
        updated_at: '2026-10-06T10:00:00Z', prompt_tokens: 100, completion_tokens: 50, llm_calls: 2,
        cost_usd: 0, pinned_expert: 'workflow/custom/io',
      },
      {
        session_id: 'sess-2', case_id: 'c2', status: 'succeeded', title: '巡检', host: '',
        updated_at: '2026-10-06T09:00:00Z', prompt_tokens: 0, completion_tokens: 0, llm_calls: 0,
        cost_usd: 0, pinned_expert: 'workflow/custom/patrol',
      },
    ],
  }),
}));
vi.mock('../../api/automations', () => ({
  listAutomations: vi.fn().mockResolvedValue({
    automations: [{ id: 'auto-1', title: '每天巡检' }],
  }),
  listAutomationRuns: vi.fn().mockResolvedValue({
    runs: [{ id: 'r1', automation_id: 'auto-1', status: 'skipped_overlap', error: '上一拍未结束', created_at: '2026-10-06T09:00:00Z' }],
  }),
}));

import { WorkflowRunsTab } from './WorkflowRunsTab';

beforeEach(() => {
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => cleanup());

describe('WorkflowRunsTab', () => {
  it('主表渲染全局运行并透出所属工作流 slug，失败筛选胶囊计数正确', async () => {
    render(<WorkflowRunsTab />);
    expect(await screen.findByText('workflow/custom/io')).toBeTruthy();
    expect(screen.getByText('workflow/custom/patrol')).toBeTruthy();
    expect(screen.getByText('失败 1')).toBeTruthy();
  });

  it('有异常拍时显形定时触发簿记段并带规则名', async () => {
    render(<WorkflowRunsTab />);
    expect(await screen.findByText('定时触发簿记')).toBeTruthy();
    expect(screen.getByText('每天巡检')).toBeTruthy();
    expect(screen.getByText('跳过·重叠')).toBeTruthy();
  });
});
