// ApprovalsView 组件测试（jsdom）：mock 列表 API，验证状态 Tab、行渲染、会话短码列与空态。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import type { ApprovalListResult } from '../../types/api';
import { ApprovalsView } from './ApprovalsView';

vi.mock('../../api/approvals', async (orig) => ({
  ...(await orig<typeof import('../../api/approvals')>()),
  listApprovals: vi.fn(async (): Promise<ApprovalListResult> => pendingTwo),
}));

import { listApprovals } from '../../api/approvals';

const mkApproval = (id: string, overrides: Record<string, unknown> = {}) => ({
  approval_id: id,
  case_id: `0913-${id.slice(-4)}`,
  status: 'pending' as const,
  request_type: 'tune',
  risk_level: 2,
  decision_note: '',
  session_id: `sess-${id}`,
  llm_risk_assessment: '',
  plan_report: '',
  expires_at: '2026-09-13T12:00:00+08:00',
  decided_by: '',
  created_at: '2026-09-13T06:00:00+08:00',
  ...overrides,
});

const pendingTwo: ApprovalListResult = {
  items: [mkApproval('appr-a'), mkApproval('appr-b', { risk_level: 4, l4_first_at: '2026-09-13T06:05:00+08:00' })],
  total: 2,
};

describe('ApprovalsView', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('渲染待审批行：短码会话列、风险 Tag、L4 二次确认态、共 N 单', async () => {
    render(<AntApp><ApprovalsView /></AntApp>);
    expect(await screen.findByText('appr-a')).toBeTruthy();
    expect(screen.getAllByText(/0913-/).length).toBeGreaterThanOrEqual(2); // 会话列显示 case 短码
    expect(screen.getByText('共 2 单')).toBeTruthy();
    expect(screen.getByText('待二次确认')).toBeTruthy(); // l4_first_at 且 pending
  });

  it('切换已驳回 Tab 拉取对应状态列表', async () => {
    const rejected: ApprovalListResult = {
      items: [mkApproval('appr-r', { status: 'rejected' as const })],
      total: 1,
    };
    vi.mocked(listApprovals).mockImplementation(async (status: string) =>
      status === 'rejected' ? rejected : pendingTwo,
    );
    render(<AntApp><ApprovalsView /></AntApp>);
    fireEvent.click(await screen.findByRole('tab', { name: '已驳回' }));
    await screen.findByText('appr-r');
    expect(listApprovals).toHaveBeenLastCalledWith('rejected'); // limit/offset 由真实 api 层缺省
  });

  it('pending 空列表显示空态插画文案', async () => {
    vi.mocked(listApprovals).mockResolvedValue({ items: [], total: 0 });
    render(<AntApp><ApprovalsView /></AntApp>);
    expect(await screen.findByText('当前没有待审批的高危操作')).toBeTruthy();
  });
});
