// @vitest-environment jsdom
// 提问卡组件测试（批次二百五十一）：pending 态选项点击=decide(approved, note=选项)，
// 终态显形答案/假设兜底；只读分享不给按钮。
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { QuestionCard } from './QuestionCard';
import * as approvalsApi from '../../api/approvals';

vi.mock('../../api/approvals', () => ({
  decide: vi.fn(() => Promise.resolve({ status: 'approved' })),
  getApproval: vi.fn(() => Promise.resolve({})),
}));

const base = {
  approval_id: 'ask-c1-1',
  case_id: 'c1',
  status: 'pending',
  request_type: 'ask_user',
  risk_level: 1,
  decision_note: '',
  session_id: 's1',
  llm_risk_assessment: '{}',
  plan_report: JSON.stringify({
    kind: 'ask_user',
    question: '目标是 A 还是 B？',
    options: ['A 机', 'B 机'],
    assumption: '缺省按 A 机处理',
    text_render: '目标是 A 还是 B？\n1. A 机\n2. B 机',
  }),
  expires_at: new Date(Date.now() + 60_000).toISOString(),
};

afterEach(cleanup);

describe('QuestionCard', () => {
  it('pending 渲染问题与选项，点击选项走 decide(approved, note)', () => {
    render(
      <AntApp>
        <QuestionCard approval={base as never} />
      </AntApp>,
    );
    expect(screen.getByText('目标是 A 还是 B？')).toBeTruthy();
    fireEvent.click(screen.getByText('2. B 机'));
    expect(approvalsApi.decide).toHaveBeenCalledWith('ask-c1-1', 'approved', '', 'B 机');
  });

  it('只读分享态无按钮，提示控制台回答', () => {
    render(
      <AntApp>
        <QuestionCard approval={base as never} readonly />
      </AntApp>,
    );
    expect(screen.queryByText('2. B 机')).toBeNull();
    expect(screen.getByText(/分享视图为只读/)).toBeTruthy();
  });

  it('expired 终态显示按声明假设继续', () => {
    render(
      <AntApp>
        <QuestionCard approval={{ ...base, status: 'expired' } as never} />
      </AntApp>,
    );
    expect(screen.getByText(/缺省按 A 机处理/)).toBeTruthy();
  });
});
