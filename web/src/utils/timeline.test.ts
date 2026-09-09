// buildTimeline 单测：审批建卡 / step 聚合 / 观测归附 / 异常 payload 防御 / 终态报告。
// 纯函数测试，不依赖 DOM（vitest node 环境默认即可）。
import { describe, expect, it } from 'vitest';
import { buildTimeline } from './timeline';
import type { ApprovalView, SessionView, StepView } from '../types/api';
import type { WireEvent } from '../types/domain';

const session: SessionView = {
  session_id: 's1',
  case_id: 'c1',
  owner: 'op',
  entry: 'trouble',
  host: 'host-1',
  status: 'running',
  current_step: '',
  title: '测试会话',
  final_report: '',
  trace_id: 't1',
};

function step(id: number, status: StepView['status'] = 'succeeded', agent = 'specialists/diag'): StepView {
  return { id, agent_slug: agent, step_type: 'diagnose', status, error: '' };
}

function ev(init: Partial<WireEvent> & { id: number; type: string }): WireEvent {
  return { level: 'info', session_id: session.session_id, occurred_at: '2026-01-01T00:00:00Z', ...init };
}

describe('buildTimeline', () => {
  it('approval_requested 建审批卡：无全量视图用 payload 占位，有视图用全量回填', () => {
    const req = ev({
      id: 1,
      type: 'approval_requested',
      payload: { approval_id: 'ap1', request_type: 'restart_nginx', risk_level: 3 },
    });

    const [placeholder] = buildTimeline(session, [], [req], {}, null);
    expect(placeholder.kind).toBe('approval');
    if (placeholder.kind === 'approval') {
      expect(placeholder.approval.approval_id).toBe('ap1');
      expect(placeholder.approval.status).toBe('pending');
      expect(placeholder.approval.request_type).toBe('restart_nginx');
      expect(placeholder.approval.risk_level).toBe(3);
    }

    const full: ApprovalView = {
      approval_id: 'ap1',
      case_id: 'c1',
      session_id: 's1',
      status: 'pending',
      request_type: 'restart_nginx',
      risk_level: 3,
      decision_note: '已电话确认',
      llm_risk_assessment: '',
      plan_report: '## 方案',
      expires_at: '2026-01-01T01:00:00Z',
      decided_by: '',
    };
    const [withView] = buildTimeline(session, [], [req], { ap1: full }, null);
    expect(withView.kind === 'approval' && withView.approval.decision_note).toBe('已电话确认');
    expect(withView.kind === 'approval' && withView.approval.plan_report).toBe('## 方案');
  });

  it('连续两个 depth=2 步骤折叠为专家会诊组，depth=1 保持独立节点', () => {
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 1, payload: { depth: 1, agent: 'planner' } }),
      ev({ id: 2, type: 'step_started', step_id: 2, payload: { depth: 2, agent: 'specialists/a' } }),
      ev({ id: 3, type: 'step_started', step_id: 3, payload: { depth: 2, agent: 'specialists/b' } }),
    ];
    const items = buildTimeline(session, [], events, {}, null);
    expect(items.map((i) => i.kind)).toEqual(['step', 'step-group']);
    const grp = items[1];
    expect(grp.kind === 'step-group' && grp.title).toBe('专家会诊');
    expect(grp.kind === 'step-group' && grp.steps.map((n) => n.step.id)).toEqual([2, 3]);
  });

  it('单成员 depth=2 组不折叠，按普通步骤渲染', () => {
    const events = [ev({ id: 1, type: 'step_started', step_id: 9, payload: { depth: 2, agent: 'specialists/a' } })];
    const items = buildTimeline(session, [], events, {}, null);
    expect(items.map((i) => i.kind)).toEqual(['step']);
    expect(items[0].kind === 'step' && items[0].node.step.id).toBe(9);
  });

  it('观测事件按 step_id 归附详情步骤：无 step_started 也就地建卡', () => {
    const steps = [step(5)];
    const events = [
      ev({
        id: 1,
        type: 'tool_call',
        step_id: 5,
        payload: { agent: 'specialists/a', tool: 'ssh.run', args: '{"cmd":"uptime"}' },
      }),
    ];
    const items = buildTimeline(session, steps, events, {}, null);
    expect(items).toHaveLength(1);
    expect(items[0].kind).toBe('step');
    if (items[0].kind === 'step') {
      expect(items[0].node.observations).toHaveLength(1);
      expect(items[0].node.observations[0].type).toBe('tool-call');
    }
  });

  it('异常 payload 不炸：缺 payload/空 approval_id/词表外事件均安全产出', () => {
    const events: WireEvent[] = [
      ev({ id: 1, type: 'reasoning', payload: undefined }), // 思考缺文本 → 丢弃
      ev({ id: 2, type: 'intent_routed', payload: undefined }), // 缺 payload 的路由卡
      ev({ id: 3, type: 'approval_requested', payload: {} }), // 缺 approval_id → 占位卡
      ev({ id: 4, type: 'report_validated', level: 'warn', payload: { warns: 'not-array' } }), // 无归属告警
      ev({ id: 5, type: 'event_from_future_version' }), // 词表外事件
    ];
    let items: ReturnType<typeof buildTimeline>;
    expect(() => {
      items = buildTimeline(session, [], events, {}, null);
    }).not.toThrow();
    expect(items!.map((i) => i.kind)).toEqual(['intent', 'approval', 'notice']);
    const notice = items!.find((i) => i.kind === 'notice');
    expect(notice!.kind === 'notice' && notice!.level).toBe('warn');
  });

  it('终态报告仅在 succeeded 且报告已拉到时追加到尾部', () => {
    const done: SessionView = { ...session, status: 'succeeded' };
    expect(buildTimeline(done, [], [], {}, '# 报告')).toEqual([{ kind: 'report', markdown: '# 报告' }]);
    expect(buildTimeline(done, [], [], {}, null)).toHaveLength(0); // 报告未拉到
    expect(buildTimeline(session, [], [], {}, '# 报告')).toHaveLength(0); // 非 succeeded 不出报告
  });
});
