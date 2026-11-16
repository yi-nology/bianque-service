// buildRounds（timeline 轮折叠分段）单测——批次二百五十三补位：既有 rounds.test.ts
// 测的是 utils/rounds.ts（LLM 轮次视图），本文件测会话轮分段与统计密度行（statsOf）。
import { describe, expect, it } from 'vitest';
import { buildRounds } from '../../runtime/projections/rounds';
import type { ApprovalView } from '../../types/api';
import type { ObservationVM, StepNodeVM, TimelineItem, WireEvent } from '../../types/domain';

const toolCall = (tool: string): ObservationVM => ({ type: 'tool-call', agent: 'a', tool, args: '{}' });

const fin = (id: number, at: string, status = 'succeeded'): WireEvent =>
  ({ id, type: 'session_finished', level: 'info', session_id: 's1', occurred_at: at, payload: { status } });

function stepNode(id: number, tools: number, prompt = 0, completion = 0): StepNodeVM {
  const obs: ObservationVM[] = [];
  for (let i = 0; i < tools; i++) obs.push(toolCall(`t${i}`));
  return {
    step: { id, agent_slug: 'specialists/a', step_type: 'diagnose', status: 'succeeded', error: '', report: '', parent_step_id: 0, seq: id, depth: 1, started_at: '', finished_at: '' } as StepNodeVM['step'],
    running: false,
    observations: obs,
    usage: prompt + completion > 0 ? { prompt, completion, calls: 1 } : undefined,
  };
}

const approvalItem = (id: number): TimelineItem =>
  ({ kind: 'approval', approval: { approval_id: `a${id}`, status: 'approved' } as unknown as ApprovalView });

describe('buildRounds stats（批次二百五十三密度行）', () => {
  it('收尾组带工具/审批/tokens 统计；user-msg/report 独立段无 stats', () => {
    const items: TimelineItem[] = [
      { kind: 'user-msg', text: 'q', queued: false, consumed: false, takeover: false, dropped: false, removed: false, ev: { id: 0, type: 'user_input', level: 'info', session_id: 's1', occurred_at: '2026-10-09T00:00:00Z', payload: {} } as WireEvent },
      { kind: 'step', node: stepNode(1, 3, 1200, 300) },
      approvalItem(2),
      { kind: 'step', node: stepNode(3, 2) },
    ];
    const segs = buildRounds(items, [fin(9, '2026-10-09T00:05:00Z')]);
    const group = segs.find((s) => s.kind === 'group');
    expect(group).toBeTruthy();
    expect(group!.stats).toEqual({ tools: 5, approvals: 1, tokens: 1500 });
    const userSeg = segs.find((s) => s.kind === 'item');
    expect(userSeg?.stats).toBeUndefined();
  });

  it('step-group 的 observations 与子环节 usage 一并计入', () => {
    const items: TimelineItem[] = [
      {
        kind: 'step-group', title: '并行', depth: 1,
        steps: [stepNode(11, 1, 100, 50), stepNode(12, 0, 0, 0)],
        observations: [toolCall('x')],
      },
    ];
    const segs = buildRounds(items, [fin(19, '2026-10-09T00:02:00Z')]);
    const group = segs.find((s) => s.kind === 'group');
    expect(group!.stats).toEqual({ tools: 2, approvals: 0, tokens: 150 });
  });

  it('live 组同样带统计（进行中可见密度）', () => {
    const items: TimelineItem[] = [{ kind: 'step', node: stepNode(31, 4) }];
    const segs = buildRounds(items, []);
    const live = segs.find((s) => s.status === 'live');
    expect(live!.stats?.tools).toBe(4);
  });
});
