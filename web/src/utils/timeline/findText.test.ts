// findTextOf 单测：⌘F 的条目文本提取（流式与树形共用的单源映射）——kind 覆盖、
// step 观测并入、报告原文透出。漏登记 kind 时这里最先红（编译期 switch 无 default）。
import { describe, expect, it } from 'vitest';
import { findTextOf, obsFindText } from '../../runtime/projections/findText';
import type { ObservationVM, WireEvent } from '../../types/domain';

const ev = {
  id: 1, type: 'user_input', level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z',
} as unknown as WireEvent;

function obs(o: Partial<ObservationVM>): ObservationVM {
  return { type: 'tool-call', tool: 'free', args: '', ...o } as ObservationVM;
}

describe('findTextOf', () => {
  it('用户消息/报告/审批按主字段取文本', () => {
    expect(
      findTextOf({
        kind: 'user-msg', text: '负载高怎么办', queued: false, consumed: true,
        takeover: false, dropped: false, removed: false, ev: ev as never,
      }),
    ).toBe('负载高怎么办');
    expect(findTextOf({ kind: 'report', markdown: '## 结论' })).toBe('## 结论');
    expect(findTextOf({ kind: 'approval', approval: { request_type: 'approval', status: 'pending' } as never })).toBe('approval pending');
  });

  it('step 并入 agent 与观测（工具名/参数/返回都能被搜到）', () => {
    const t = findTextOf({
      kind: 'step',
      node: {
        step: { id: 1, agent_slug: 'platform/ask-ops' } as never,
        running: false,
        observations: [
          obs({ type: 'tool-call', tool: 'get_logs', args: '--since 1h' }),
          obs({ type: 'tool-result', output: '无异常' }),
          obs({ type: 'execution', cmd: 'df -h', output: '/dev/sda1 80%' }),
        ],
      },
    });
    expect(t).toContain('platform/ask-ops');
    expect(t).toContain('get_logs --since 1h');
    expect(t).toContain('无异常');
    expect(t).toContain('df -h /dev/sda1 80%');
  });

  it('step-group 带组标题与成员 agent；notice 原文透出', () => {
    const t = findTextOf({
      kind: 'step-group',
      title: '专家会诊',
      depth: 2,
      steps: [{ step: { id: 2, agent_slug: 'specialists/memory-analysis' } as never, running: false, observations: [] }],
      observations: [],
    });
    expect(t).toContain('专家会诊');
    expect(t).toContain('specialists/memory-analysis');
    expect(findTextOf({ kind: 'notice', level: 'info', text: '权限档切换：确认 → 计划', subtle: false, ev: ev as never })).toContain('权限档切换');
  });
});

describe('obsFindText', () => {
  it('四类观测各有取法；缺 text 的观测回落空串', () => {
    expect(obsFindText(obs({ type: 'tool-call', tool: 'free', args: '-m' }))).toBe('free -m');
    expect(obsFindText(obs({ type: 'tool-result', output: 'ok' }))).toBe('ok');
    expect(obsFindText(obs({ type: 'execution', cmd: 'uptime', output: 'up 3 days' }))).toBe('uptime up 3 days');
    expect(obsFindText(obs({ type: 'reply', text: '中间答复' }))).toBe('中间答复');
    expect(obsFindText({ type: 'reply' } as ObservationVM)).toBe('');
  });
});
