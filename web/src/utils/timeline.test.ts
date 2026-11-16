// buildTimeline 单测：审批建卡 / step 聚合 / 观测归附 / 异常 payload 防御 / 终态报告。
// 纯函数测试，不依赖 DOM（vitest node 环境默认即可）。
import { describe, expect, it } from 'vitest';
import { conversationItems } from '../runtime/projections/conversation';
import { buildRounds } from '../runtime/projections/rounds';
import type { ApprovalView, SessionView, StepView } from '../types/api';
import type { TimelineItem, WireEvent } from '../types/domain';

// 旧签名薄包装：原 utils/timeline.ts 转调壳已删（批次 592），测试直调投影层。
function buildTimeline(
  session: SessionView,
  steps: StepView[],
  events: WireEvent[],
  approvals: Record<string, ApprovalView>,
  report: string | null,
): TimelineItem[] {
  return conversationItems({ session, steps, events, approvals, report });
}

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
  prompt_tokens: 0,
  completion_tokens: 0,
  llm_calls: 0,
  cost_usd: 0,
  pinned_expert: '',
  policy_mode: '',
  thinking: '',
  auto_continues: 0,
  goal_status: '',
  goal_iteration: 0,
  cluster: '',
  goal_next_action: '',
  memory_summary: '',
  memory_pendings: 0,
  conv_mode: '',
  custom_instruction: '',
  target_pending: false,
  pending_question: '',
  pending_options: '',
};

function step(id: number, status: StepView['status'] = 'succeeded', agent = 'specialists/diag'): StepView {
  return {
    id,
    agent_slug: agent,
    step_type: 'diagnose',
    status,
    error: '',
    report: '',
    parent_step_id: 0,
    seq: id,
    depth: 1,
    started_at: '',
    finished_at: '',
  };
}

function ev(init: Partial<WireEvent> & { id: number; type: string }): WireEvent {
  return { level: 'info', session_id: session.session_id, occurred_at: '2026-01-01T00:00:00Z', ...init };
}

describe('buildTimeline', () => {
  it('model_fallback（批次二百五十二）：悬空档案落 warn notice，文本含档案名与回落链', () => {
    const items = buildTimeline(session, [], [ev({
      id: 1,
      type: 'model_fallback',
      level: 'warn',
      payload: { profile: 'gold', returned_model: 'default-m' },
    })], {}, null);
    const notice = items.find((i) => i.kind === 'notice');
    expect(notice).toBeTruthy();
    expect(notice!.kind === 'notice' && notice!.level).toBe('warn');
    expect(notice!.kind === 'notice' && notice!.text).toContain('gold');
    expect(notice!.kind === 'notice' && notice!.text).toContain('default-m');
  });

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
      created_at: '2026-01-01T00:00:00Z',
    };
    const [withView] = buildTimeline(session, [], [req], { ap1: full }, null);
    expect(withView.kind === 'approval' && withView.approval.decision_note).toBe('已电话确认');
    expect(withView.kind === 'approval' && withView.approval.plan_report).toBe('## 方案');
  });

  it('连续两个 depth=2 步骤折叠为专家会诊组，depth=1 保持独立节点（缺详情骨架时回退专家会诊）', () => {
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

  it('巡检父环节的并行组标题为「巡检采集」，非巡检父环节仍为「专家会诊」', () => {
    const patrol = { ...step(1, 'running', 'workflow/system-patrol') };
    const childA = { ...step(2, 'running', 'specialists/io-analysis'), parent_step_id: 1, depth: 2 };
    const childB = { ...step(3, 'running', 'specialists/ask-ops'), parent_step_id: 1, depth: 2 };
    const faultParent = { ...step(4, 'running', 'workflow/fault-diagnosis') };
    const childC = { ...step(5, 'running', 'specialists/memory-analysis'), parent_step_id: 4, depth: 2 };
    const childD = { ...step(6, 'running', 'specialists/network-analysis'), parent_step_id: 4, depth: 2 };
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 1, payload: { depth: 1, agent: 'workflow/system-patrol' } }),
      ev({ id: 2, type: 'step_started', step_id: 2, payload: { depth: 2, agent: 'specialists/io-analysis' } }),
      ev({ id: 3, type: 'step_started', step_id: 3, payload: { depth: 2, agent: 'specialists/ask-ops' } }),
      ev({ id: 4, type: 'step_started', step_id: 4, payload: { depth: 1, agent: 'workflow/fault-diagnosis' } }),
      ev({ id: 5, type: 'step_started', step_id: 5, payload: { depth: 2, agent: 'specialists/memory-analysis' } }),
      ev({ id: 6, type: 'step_started', step_id: 6, payload: { depth: 2, agent: 'specialists/network-analysis' } }),
    ];
    const items = buildTimeline(session, [patrol, childA, childB, faultParent, childC, childD], events, {}, null);
    const groups = items.filter((i) => i.kind === 'step-group');
    expect(groups).toHaveLength(2);
    expect(groups[0].kind === 'step-group' && groups[0].title).toBe('巡检采集');
    expect(groups[1].kind === 'step-group' && groups[1].title).toBe('专家会诊');
  });

  it('单成员 depth=2 组不折叠，按普通步骤渲染', () => {
    const events = [ev({ id: 1, type: 'step_started', step_id: 9, payload: { depth: 2, agent: 'specialists/a' } })];
    const items = buildTimeline(session, [], events, {}, null);
    expect(items.map((i) => i.kind)).toEqual(['step']);
    expect(items[0].kind === 'step' && items[0].node.step.id).toBe(9);
  });

  it('通用顾问父环节的并行组标题为「通用评估勘探」，step_started label 进节点（批次一百八十四）', () => {
    const parent = { ...step(1, 'running', 'platform/generalist') };
    const lens = (id: number) => ({ ...step(id, 'running', 'platform/generalist'), parent_step_id: 1, depth: 2 });
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 1, payload: { depth: 1, agent: 'platform/generalist', label: '评估流' } }),
      ev({ id: 2, type: 'step_started', step_id: 2, payload: { depth: 2, agent: 'platform/generalist', label: '勘探·站内' } }),
      ev({ id: 3, type: 'step_started', step_id: 3, payload: { depth: 2, agent: 'platform/generalist', label: '勘探·外部' } }),
      ev({ id: 4, type: 'step_started', step_id: 4, payload: { depth: 2, agent: 'platform/generalist', label: '勘探·方案' } }),
    ];
    const items = buildTimeline(session, [parent, lens(2), lens(3), lens(4)], events, {}, null);
    const grp = items.find((i) => i.kind === 'step-group');
    expect(grp?.kind === 'step-group' && grp.title).toBe('通用评估勘探');
    expect(grp?.kind === 'step-group' && grp.steps.map((n) => n.label)).toEqual([
      '勘探·站内',
      '勘探·外部',
      '勘探·方案',
    ]);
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

  it('step_finished 立即置非 running 并补终态（不等详情重拉）', () => {
    const steps = [step(5, 'running')];
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 5, payload: { depth: 1, agent: 'specialists/diag' } }),
      ev({ id: 2, type: 'step_finished', step_id: 5, payload: { agent: 'specialists/diag', status: 'succeeded' } }),
    ];
    const items = buildTimeline(session, steps, events, {}, null);
    expect(items).toHaveLength(1);
    if (items[0].kind !== 'step') return fail('应产出 step 节点');
    expect(items[0].node.running).toBe(false);
    expect(items[0].node.step.status).toBe('succeeded');
  });

  it('llm_usage 按 step_id 归附节点用量；text 事件产出中间答复观测', () => {
    const steps = [step(5)];
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 5, payload: { depth: 1, agent: 'specialists/diag' } }),
      ev({
        id: 2,
        type: 'llm_usage',
        step_id: 5,
        payload: { agent: 'specialists/diag', model: 'glm-5', prompt_tokens: 1200, completion_tokens: 300, iteration: 1 },
      }),
      ev({
        id: 3,
        type: 'llm_usage',
        step_id: 5,
        payload: { agent: 'specialists/diag', model: 'glm-5', prompt_tokens: 800, completion_tokens: 200, iteration: 2 },
      }),
      ev({ id: 4, type: 'text', step_id: 5, payload: { agent: 'specialists/diag', text: '初步判断内存压力偏高', iteration: 2 } }),
    ];
    const items = buildTimeline(session, steps, events, {}, null);
    expect(items).toHaveLength(1);
    if (items[0].kind !== 'step') return fail('应产出 step 节点');
    expect(items[0].node.usage).toEqual({ prompt: 2000, completion: 500, calls: 2 });
    expect(items[0].node.roundUsage?.[1]).toEqual({ prompt: 1200, completion: 300, calls: 1 });
    expect(items[0].node.roundUsage?.[2]).toEqual({ prompt: 800, completion: 200, calls: 1 });
    expect(items[0].node.observations).toEqual([
      { type: 'reply', agent: 'specialists/diag', text: '初步判断内存压力偏高', iteration: 2 },
    ]);
  });

  it('execution 事件携带 host：目标机标注进入执行观测', () => {
    const steps = [step(5, 'running', 'workflow/heal-execute')];
    const events = [
      ev({
        id: 1,
        type: 'execution_result',
        step_id: 5,
        payload: { seq: 1, cmd: 'systemctl restart nginx', host: 'ubuntu-lab', output: 'ok' },
      }),
      ev({
        id: 2,
        type: 'execution_error',
        step_id: 5,
        payload: { seq: 2, cmd: 'reboot', host: 'prod-web-1', error: 'permission denied' },
      }),
      // 旧事件（后端未升级）无 host 字段：安全降级为 undefined。
      ev({ id: 3, type: 'execution_result', step_id: 5, payload: { seq: 3, cmd: 'df -h', output: '' } }),
    ];
    const items = buildTimeline(session, steps, events, {}, null);
    expect(items).toHaveLength(1);
    if (items[0].kind !== 'step') return fail('应产出 step 节点');
    const execs = items[0].node.observations.filter((o) => o.type === 'execution');
    expect(execs).toEqual([
      { type: 'execution', seq: 1, cmd: 'systemctl restart nginx', output: 'ok', error: '', host: 'ubuntu-lab' },
      { type: 'execution', seq: 2, cmd: 'reboot', output: '', error: 'permission denied', host: 'prod-web-1' },
      { type: 'execution', seq: 3, cmd: 'df -h', output: '', error: '', host: undefined },
    ]);
  });

  function fail(msg: string): never {
    throw new Error(msg);
  }
});

describe('buildTimeline user_input', () => {
  const userMsgs = (items: ReturnType<typeof buildTimeline>) =>
    items.filter((i): i is Extract<TimelineItem, { kind: 'user-msg' }> => i.kind === 'user-msg');

  it('用户输入渲染为聊天气泡：普通注入无标签，排队注入标「排队中」', () => {
    const plain = ev({ id: 1, type: 'user_input', payload: { text: '内存OOM' } });
    const queued = ev({ id: 2, type: 'user_input', payload: { text: '顺便看下磁盘 IO', queued: true } });

    const msgs = userMsgs(buildTimeline(session, [], [plain, queued], {}, null));
    expect(msgs).toHaveLength(2);
    expect(msgs[0]).toMatchObject({ text: '内存OOM', queued: false, consumed: false });
    expect(msgs[1]).toMatchObject({ text: '顺便看下磁盘 IO', queued: true, consumed: false });
  });

  it('goal_continuation 合成消息带轮次号（系统续跑卡渲染依据）', () => {
    const goal = ev({ id: 1, type: 'user_input', payload: { text: '【目标续跑】…', goal_continuation: true, iteration: 2 } });

    const msgs = userMsgs(buildTimeline(session, [], [goal], {}, null));
    expect(msgs).toHaveLength(1);
    expect(msgs[0].goalContinuation).toBe(2);
    expect(msgs[0].queued).toBe(false);
  });

  it('排队注入其后出现新一轮 session_created → 标签翻「已续跑」', () => {
    const queued = ev({ id: 2, type: 'user_input', payload: { text: '顺便看下磁盘 IO', queued: true } });
    const restart = ev({ id: 3, type: 'session_created', payload: { entry: 'incident', host: 'localhost' } });

    const msgs = userMsgs(buildTimeline(session, [], [queued, restart], {}, null));
    expect(msgs).toHaveLength(1);
    expect(msgs[0].consumed).toBe(true);
  });
});

describe('buildTimeline goal 生命周期事件', () => {
  const notices = (items: ReturnType<typeof buildTimeline>) =>
    items.filter((i): i is Extract<TimelineItem, { kind: 'notice' }> => i.kind === 'notice');

  it('goal_set/goal_verified/goal_completed 渲染为时间线通知卡（轮次号与结论随卡）', () => {
    const set = ev({ id: 1, type: 'goal_set', payload: { objective: '查清负载根因' } });
    const verified = ev({ id: 2, type: 'goal_verified', payload: { passed: false, iteration: 1, next_action: '补内存证据' } });
    const done = ev({ id: 3, type: 'goal_completed', payload: { iteration: 2 } });

    const ns = notices(buildTimeline(session, [], [set, verified, done], {}, null));
    expect(ns.map((n) => n.text)).toEqual([
      '🎯 目标已绑定：查清负载根因',
      '🎯 目标核验：未达成——补内存证据（第 1 轮）',
      '🎯 目标达成，验证器放行收敛（共 2 轮）',
    ]);
  });

  it('clarify_asked 渲染为澄清提示', () => {
    const asked = ev({ id: 1, type: 'clarify_asked', payload: { question: '要查哪个域？' } });
    const ns = notices(buildTimeline(session, [], [asked], {}, null));
    expect(ns[0].text).toBe('❓ 向你澄清：要查哪个域？');
  });

  it('history_compacted 渲染为压缩通知卡（摘要字数/保留轮数/前后估算 token 随卡）', () => {
    const compacted = ev({
      id: 1,
      type: 'history_compacted',
      payload: { before_tokens: 2400, after_tokens: 620, summary_chars: 380, pending_count: 1 },
    });
    const ns = notices(buildTimeline(session, [], [compacted], {}, null));
    expect(ns[0].text).toBe('🗜️ 跨轮历史已压缩：摘要 380 字 + 保留 1 轮结论原文（估算 2400 → 620 token）');
  });
});

describe('buildTimeline intent_routed 决策树', () => {
  const intentItems = (items: ReturnType<typeof buildTimeline>) =>
    items.filter((i): i is Extract<TimelineItem, { kind: 'intent' }> => i.kind === 'intent');

  it('payload.trace 合法 → 决策树视图模型（winner 标记与 detail 保留）', () => {
    const routed = ev({
      id: 1,
      type: 'intent_routed',
      payload: {
        target: 'specialists/io-analysis',
        priority: 'P6',
        source: 'disambig',
        reason: '消歧命中「检查」',
        trace: [
          { layer: 'hard', label: '硬规则（执行/kill）', hit: false, detail: '无处置/执行意图词' },
          { layer: 'disambig', label: '消歧「检查」', hit: true, detail: '命中消歧关键词' },
          { layer: 'disambig', label: '「检查」→ specialists/io-analysis', hit: true, winner: true, detail: 'IO/存储域内检查' },
        ],
      },
    });

    const [item] = intentItems(buildTimeline(session, [], [routed], {}, null));
    expect(item.trace).toHaveLength(3);
    expect(item.trace![0]).toMatchObject({ layer: 'hard', hit: false, winner: undefined });
    expect(item.trace![2]).toMatchObject({ layer: 'disambig', hit: true, winner: true, detail: 'IO/存储域内检查' });
    expect(item.trace!.filter((n) => n.winner)).toHaveLength(1);
  });

  it('payload.autonomy 自主面标记透传（批次一百六十一）：有则带值、无则 undefined', () => {
    const mk = (autonomy: unknown) =>
      ev({
        id: 1,
        type: 'intent_routed',
        payload: {
          target: 'specialists/security-assistant',
          source: 'disambig',
          reason: '自主入口压缩反问：机器身份会话无人应答澄清，自动取首选分支「安全审计」',
          ...(autonomy !== undefined ? { autonomy } : {}),
        },
      });

    const [withTag] = intentItems(buildTimeline(session, [], [mk('clarify_auto')], {}, null));
    expect(withTag.autonomy).toBe('clarify_auto');
    const [memory] = intentItems(buildTimeline(session, [], [mk('memory_hint')], {}, null));
    expect(memory.autonomy).toBe('memory_hint');
    const [without] = intentItems(buildTimeline(session, [], [mk(undefined)], {}, null));
    expect(without.autonomy).toBeUndefined();
  });

  it('LLM 胜出且词表命中被抢跑 → 琥珀分歧节点原样保留（路由复盘取证）', () => {
    const routed = ev({
      id: 1,
      type: 'intent_routed',
      payload: {
        target: 'workflow/system-patrol',
        source: 'llm',
        trace: [
          { layer: 'llm', label: 'LLM → system-patrol', hit: true, winner: true, detail: 'conf=0.90 健康检查' },
          { layer: 'keyword', label: '「内存泄漏」→ specialists/memory-analysis', hit: true, detail: '被 LLM 抢跑（P6）' },
        ],
      },
    });

    const [item] = intentItems(buildTimeline(session, [], [routed], {}, null));
    expect(item.trace).toBeDefined();
    const suppressed = item.trace!.find((n) => n.layer === 'keyword');
    expect(suppressed).toMatchObject({ hit: true, winner: undefined, detail: '被 LLM 抢跑（P6）' });
  });

  it('异常 trace 形态不炸：非数组/条目缺 label → 无树退化', () => {
    const bad1 = ev({ id: 1, type: 'intent_routed', payload: { target: 'self', trace: 'oops' } });
    const bad2 = ev({ id: 2, type: 'intent_routed', payload: { target: 'self', trace: [{ hit: true }, 'x', null] } });
    const bad3 = ev({ id: 3, type: 'intent_routed', payload: { target: 'self', trace: [] } });

    const items = intentItems(buildTimeline(session, [], [bad1, bad2, bad3], {}, null));
    expect(items).toHaveLength(3);
    for (const item of items) {
      expect(item.trace).toBeUndefined();
      expect(item.target).toBe('self'); // 卡面其余字段不受影响
    }
  });
});

describe('buildTimeline verdict_judged 合议卡', () => {
  const verdictItems = (items: ReturnType<typeof buildTimeline>) =>
    items.filter((i): i is Extract<TimelineItem, { kind: 'verdict' }> => i.kind === 'verdict');

  it('成功态 → verdict 卡：stances/confidence 入卡，source_slug 留在 payload', () => {
    const judged = ev({
      id: 1,
      type: 'verdict_judged',
      payload: {
        flow: 'patrol',
        trigger: 'confidence_divergence',
        stances: [
          { agent: 'specialists/memory-analysis', stance: 'adopt' },
          { agent: 'specialists/io-analysis', stance: 'reject' },
        ],
        confidence: 'medium',
        source_slug: 'specialists/memory-analysis',
      },
    });
    const [item] = verdictItems(buildTimeline(session, [], [judged], {}, null));
    expect(item.stances).toEqual([
      { agent: 'specialists/memory-analysis', stance: 'adopt' },
      { agent: 'specialists/io-analysis', stance: 'reject' },
    ]);
    expect(item.confidence).toBe('medium');
    expect(item.ev.payload?.source_slug).toBe('specialists/memory-analysis');
  });

  it('跳过态（skipped=judge_error）→ 空 stances/空 confidence，卡面载荷原样保留', () => {
    const skipped = ev({
      id: 1,
      type: 'verdict_judged',
      level: 'warn',
      payload: { flow: 'patrol', trigger: 'confidence_divergence', skipped: 'judge_error' },
    });
    const [item] = verdictItems(buildTimeline(session, [], [skipped], {}, null));
    expect(item.stances).toEqual([]);
    expect(item.confidence).toBe('');
    expect(item.ev.payload?.skipped).toBe('judge_error');
  });

  it('批次一百三十一：trigger/calibration/coverage_gap 入卡载荷（异常形态不炸）', () => {
    const judged = ev({
      id: 1,
      type: 'verdict_judged',
      payload: {
        flow: 'fault_chain',
        trigger: 'action_conflict',
        stances: [{ agent: 'specialists/a', stance: 'adopt' }],
        confidence: 'medium',
        calibration: 'clamped_over',
        coverage_gap: ['specialists/b', 'specialists/c'],
      },
    });
    const [item] = verdictItems(buildTimeline(session, [], [judged], {}, null));
    expect(item.trigger).toBe('action_conflict');
    expect(item.calibration).toBe('clamped_over');
    expect(item.coverageGap).toEqual(['specialists/b', 'specialists/c']);
    // 异常形态：非字符串/非数组一律 undefined，不炸不误显。
    const bad = ev({
      id: 2,
      type: 'verdict_judged',
      payload: { trigger: 42, calibration: { x: 1 }, coverage_gap: 'oops' },
    });
    const [badItem] = verdictItems(buildTimeline(session, [], [bad], {}, null));
    expect(badItem.trigger).toBeUndefined();
    expect(badItem.calibration).toBeUndefined();
    expect(badItem.coverageGap).toBeUndefined();
  });

  it('异常 stances 形态（非数组）不炸；合议卡入列前先收口并行专家组', () => {
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 2, payload: { depth: 2, agent: 'specialists/a' } }),
      ev({ id: 2, type: 'step_started', step_id: 3, payload: { depth: 2, agent: 'specialists/b' } }),
      ev({ id: 3, type: 'verdict_judged', payload: { stances: 'oops' } }),
    ];
    const items = buildTimeline(session, [], events, {}, null);
    // 组先收口再入卡：时间线顺序 = 事件顺序（否则 verdict 卡会跳到专家组之前）
    expect(items.map((i) => i.kind)).toEqual(['step-group', 'verdict']);
    const [item] = verdictItems(items);
    expect(item.stances).toEqual([]);
  });
});

// MCP 信封剥壳：tool_result 转义串 → 内层 JSON 美化；非契约形态原样。
describe('unwrapToolResult', () => {
  it('信封形态剥壳并美化内层 JSON', async () => {
    const { unwrapToolResult } = await import('../runtime/projections/mappers');
    const raw = '{"content":[{"type":"text","text":"{\\n  \\"local\\": true,\\n  \\"reachable\\": true,\\n  \\"host\\": \\"localhost\\"\\n}"}]}';
    const out = unwrapToolResult(raw);
    expect(out).toBe('{\n  "local": true,\n  "reachable": true,\n  "host": "localhost"\n}');
  });
  it('内层非 JSON（纯文本错误）剥壳保留原文', async () => {
    const { unwrapToolResult } = await import('../runtime/projections/mappers');
    const raw = '{"content":[{"type":"text","text":"host 不可达: 连接超时"}]}';
    expect(unwrapToolResult(raw)).toBe('host 不可达: 连接超时');
  });
  it('整体非 JSON 与已是干净 JSON 的原样/透传', async () => {
    const { unwrapToolResult } = await import('../runtime/projections/mappers');
    expect(unwrapToolResult('不是 JSON')).toBe('不是 JSON');
    expect(unwrapToolResult('{"local":true}')).toBe('{\n  "local": true\n}');
  });
});

describe('unwrapToolResult 多行值还原', () => {
  it('字符串值内的 \\n 还原为真实换行（运维多行输出可读）', async () => {
    const { unwrapToolResult } = await import('../runtime/projections/mappers');
    const raw = '{"content":[{"type":"text","text":"{\\"firewall\\": \\"no iptables\\\\n===\\\\nno firewalld\\\\n\\"}"}]}';
    const out = unwrapToolResult(raw);
    expect(out).not.toContain('\\n');
    expect(out).toContain('no iptables\n===\nno firewalld');
  });
});

describe('isReportShaped / text 事件去噪', () => {
  it('统一报告形态的 text 事件不产出中间答复观测', async () => {
    const mod = await import('../runtime/projections/mappers');
    const reportText = '{"agent_name":"IO Agent","domain":"IO","conclusion":"磁盘健康","confidence":"high","summary":"s"}';
    expect(mod.isReportShaped(reportText)).toBe(true);
    const ev = { id: 9, type: 'text', level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z', payload: { agent: 'specialists/io', text: reportText } } as Parameters<typeof mod.obsFromEvent>[0];
    expect(mod.obsFromEvent(ev)).toBeNull();
  });
  it('普通中间答复（散文）不受影响', async () => {
    const mod = await import('../runtime/projections/mappers');
    const ev = { id: 10, type: 'text', level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z', payload: { agent: 'specialists/io', text: '正在并行采集网络与磁盘信息' } } as Parameters<typeof mod.obsFromEvent>[0];
    const obs = mod.obsFromEvent(ev);
    expect(obs?.type).toBe('reply');
  });
});

describe('user-msg 排队气泡状态机（中断/接管）', () => {
  it('takeover 注入带 takeover 标记；取消终局后排队消息翻 dropped（steered 终局不算）', () => {
    const queued = ev({ id: 2, type: 'user_input', payload: { text: '补一句', queued: true } });
    const takeover = ev({ id: 3, type: 'user_input', payload: { text: '改查磁盘', queued: true, takeover: true } });
    const cancelFin = ev({ id: 4, type: 'session_finished', level: 'warn', payload: { status: 'cancelled' } });
    const items = buildTimeline(session, [], [ev({ id: 1, type: 'session_created', payload: {} }), queued, cancelFin], {}, null);
    const msgs = items.filter((i) => i.kind === 'user-msg') as Extract<TimelineItem, { kind: 'user-msg' }>[];
    expect(msgs[0].dropped).toBe(true);
    expect(msgs[0].consumed).toBe(false);

    // steered 终局不是「作废」：接管轮其后必开新一轮，消息不算被丢弃。
    const steeredFin = ev({ id: 4, type: 'session_finished', level: 'info', payload: { status: 'cancelled', steered: true, continued: true } });
    const items2 = buildTimeline(session, [], [ev({ id: 1, type: 'session_created', payload: {} }), takeover, steeredFin], {}, null);
    const msgs2 = items2.filter((i) => i.kind === 'user-msg') as Extract<TimelineItem, { kind: 'user-msg' }>[];
    expect(msgs2[0].takeover).toBe(true);
    expect(msgs2[0].dropped).toBe(false);
  });

  it('consumed 优先于 dropped：取消后又有新一轮，排队消息已续跑', () => {
    const queued = ev({ id: 2, type: 'user_input', payload: { text: '补一句', queued: true } });
    const items = buildTimeline(
      session,
      [],
      [
        ev({ id: 1, type: 'session_created', payload: {} }),
        queued,
        ev({ id: 3, type: 'session_finished', level: 'warn', payload: { status: 'cancelled' } }),
        ev({ id: 4, type: 'session_created', payload: {} }),
      ],
      {},
      null,
    );
    const msgs = items.filter((i) => i.kind === 'user-msg') as Extract<TimelineItem, { kind: 'user-msg' }>[];
    expect(msgs[0].consumed).toBe(true);
    expect(msgs[0].dropped).toBe(false);
  });

  it('tool_identity_violation 渲染红色违规卡：声明/实得/校验和/动作齐全', () => {
    const items = buildTimeline(
      session,
      [],
      [
        ev({
          id: 1,
          level: 'error',
          type: 'tool_identity_violation',
          payload: {
            tool: 'use_skill', violation: 'name_mismatch', requested: 'skill-a',
            resolved: 'skill-b', checksum: 'ab12cd34ef56ab12', agent: 'ask-ops',
          },
        }),
      ],
      {},
      null,
    );
    expect(items).toHaveLength(1);
    const notice = items[0] as Extract<TimelineItem, { kind: 'notice' }>;
    expect(notice.kind).toBe('notice');
    expect(notice.level).toBe('error');
    expect(notice.subtle).toBe(false);
    expect(notice.text).toContain('name_mismatch');
    expect(notice.text).toContain('skill-a');
    expect(notice.text).toContain('skill-b');
    expect(notice.text).toContain('ab12cd34ef56ab12');
  });

  it('tool_pairing_leak 渲染橙色配对异常卡：reason 中文化', () => {
    const items = buildTimeline(
      session,
      [],
      [
        ev({
          id: 1,
          level: 'warn',
          type: 'tool_pairing_leak',
          payload: { reason: 'declared_not_executed', call_id: 't3', tool: 'use_skill' },
        }),
        ev({
          id: 2,
          level: 'warn',
          type: 'tool_pairing_leak',
          payload: { reason: 'unpaired_result', call_id: 't4', tool: 'shell_exec' },
        }),
      ],
      {},
      null,
    );
    expect(items).toHaveLength(2);
    const n1 = items[0] as Extract<TimelineItem, { kind: 'notice' }>;
    const n2 = items[1] as Extract<TimelineItem, { kind: 'notice' }>;
    expect(n1.level).toBe('warn');
    expect(n1.text).toContain('声明未执行');
    expect(n1.text).toContain('t3');
    expect(n2.text).toContain('无声明结果');
    expect(n2.text).toContain('t4');
  });
});

describe('buildRounds 轮级折叠分段', () => {
  const fin = (id: number, at: string, status: string, extra?: Record<string, unknown>) =>
    ev({ id, type: 'session_finished', occurred_at: at, payload: { status, ...extra } });

  it('两轮会话：成功轮收合（含收尾耗时）、异常轮强制展开、用户气泡独立', () => {
    const events = [
      ev({ id: 1, type: 'session_created', occurred_at: '2026-01-01T00:00:00Z', payload: { entry: 'incident' } }),
      ev({ id: 2, type: 'user_input', occurred_at: '2026-01-01T00:00:01Z', payload: { text: '查内存' } }),
      ev({ id: 3, type: 'step_started', occurred_at: '2026-01-01T00:00:02Z', step_id: 1, payload: { depth: 1, agent: 'specialists/memory-analysis' } }),
      ev({ id: 4, type: 'step_finished', occurred_at: '2026-01-01T00:00:30Z', step_id: 1, payload: { status: 'succeeded' } }),
      fin(5, '2026-01-01T00:00:31Z', 'succeeded'),
      ev({ id: 6, type: 'user_input', occurred_at: '2026-01-01T00:01:00Z', payload: { text: '再查网络' } }),
      ev({ id: 7, type: 'step_started', occurred_at: '2026-01-01T00:01:02Z', step_id: 2, payload: { depth: 1, agent: 'specialists/network-analysis' } }),
      ev({ id: 8, type: 'step_finished', occurred_at: '2026-01-01T00:01:20Z', step_id: 2, payload: { status: 'failed' } }),
      fin(9, '2026-01-01T00:01:21Z', 'failed', { error: 'boom' }),
    ];
    // steps 带真实起止时间（真实场景由会话详情下发；纯事件回放无时间则不显示耗时）
    const steps = [
      { id: 1, agent_slug: 'specialists/memory-analysis', step_type: 'readonly', status: 'succeeded', error: '', parent_step_id: 0, seq: 1, depth: 1, started_at: '2026-01-01T00:00:02Z', finished_at: '2026-01-01T00:00:30Z' },
      { id: 2, agent_slug: 'specialists/network-analysis', step_type: 'readonly', status: 'failed', error: '', parent_step_id: 0, seq: 2, depth: 1, started_at: '2026-01-01T00:01:02Z', finished_at: '2026-01-01T00:01:20Z' },
    ] as StepView[];
    const items = buildTimeline(session, steps, events, {}, null);
    const segs = buildRounds(items, events.filter((e) => e.type === 'session_finished'));

    // 结构：起点独立 → 气泡独立 → 成功轮组（可收合） → 气泡独立 → 失败轮组（强制展开）
    expect(segs[0].kind).toBe('item');
    expect(segs[0].item?.kind).toBe('session-start');
    expect(segs[1].item?.kind).toBe('user-msg');
    expect(segs[2].kind).toBe('group');
    expect(segs[2].status).toBe('succeeded');
    expect(segs[2].collapsible).toBe(true);
    expect(segs[2].startedAt).toBe('2026-01-01T00:00:02Z');
    expect(segs[2].endedAt).toBe('2026-01-01T00:00:31Z');
    expect(segs[3].item?.kind).toBe('user-msg');
    expect(segs[4].kind).toBe('group');
    expect(segs[4].status).toBe('failed');
    expect(segs[4].collapsible).toBe(false); // 异常轮强制展开
  });

  it('进行中无收尾 → live 组恒展开；报告卡独立外露', () => {
    const events = [
      ev({ id: 1, type: 'user_input', occurred_at: '2026-01-01T00:00:01Z', payload: { text: '查内存' } }),
      ev({ id: 2, type: 'step_started', occurred_at: '2026-01-01T00:00:02Z', step_id: 1, payload: { depth: 1, agent: 'specialists/memory-analysis' } }),
    ];
    const items = buildTimeline(
      { ...session, status: 'running' },
      [],
      events,
      {},
      null,
    );
    const segs = buildRounds(items, []);
    const live = segs.filter((x) => x.kind === 'group' && x.status === 'live');
    expect(live.length).toBe(1);
    expect(live[0].collapsible).toBe(false);
    expect(segs[0].item?.kind).toBe('user-msg');
  });

  it('needs_review 收合组：状态标待复核', () => {
    const events = [
      ev({ id: 1, type: 'user_input', occurred_at: '2026-01-01T00:00:01Z', payload: { text: '查内存' } }),
      ev({ id: 2, type: 'step_started', occurred_at: '2026-01-01T00:00:02Z', step_id: 1, payload: { depth: 1, agent: 'specialists/memory-analysis' } }),
      fin(3, '2026-01-01T00:00:31Z', 'succeeded', { needs_review: true }),
    ];
    const items = buildTimeline(session, [], events, {}, null);
    const segs = buildRounds(items, events.filter((e) => e.type === 'session_finished'));
    expect(segs[1].status).toBe('needs_review');
    expect(segs[1].collapsible).toBe(true);
  });
});

// 批次一百五十一：重试折叠——同 agent 连续 failed+后继 succeeded → failed 项折叠进
// 成功节点 retries（计数+原因），主时间线移除；跨 agent 失败史与尾部失败保留不折。
describe('buildTimeline 重试折叠', () => {
  // 事件 id（排序）与 step_id（节点归附键）分离：start/finish 对用同 step_id。
  function stepStart(eventId: number, stepId: number, agent: string) {
    return { id: eventId, type: 'step_started', step_id: stepId, payload: { agent, depth: 0 } } as unknown as WireEvent;
  }
  function stepEv(eventId: number, stepId: number, agent: string, status: 'succeeded' | 'failed') {
    return {
      id: eventId,
      type: 'step_finished',
      step_id: stepId,
      payload: { agent, status },
    } as unknown as WireEvent;
  }
  const mk = (events: WireEvent[]) => buildTimeline(session, [], events, {}, null);
  const stepItems = (items: ReturnType<typeof buildTimeline>) =>
    items.filter((i): i is Extract<TimelineItem, { kind: 'step' }> => i.kind === 'step');

  it('同 agent 两失败+一成功 → 失败折叠进成功节点 retries', () => {
    const events = [
      stepStart(1, 101, 'workflow/heal-plan'),
      stepEv(2, 101, 'workflow/heal-plan', 'failed'),
      stepStart(3, 102, 'workflow/heal-plan'),
      stepEv(4, 102, 'workflow/heal-plan', 'failed'),
      stepStart(5, 103, 'workflow/heal-plan'),
      stepEv(6, 103, 'workflow/heal-plan', 'succeeded'),
    ];
    const items = stepItems(mk(events));
    expect(items).toHaveLength(1); // 失败项折叠移除
    expect(items[0].node.step.status).toBe('succeeded');
    expect(items[0].node.retries?.count).toBe(2);
    expect(items[0].node.retries?.errors.every((e) => e.length > 0)).toBe(true);
  });

  it('跨 agent 失败史不折叠；尾部失败（无后继成功）保留', () => {
    const events = [
      stepStart(1, 201, 'workflow/heal-plan'),
      stepEv(2, 201, 'workflow/heal-plan', 'failed'),
      stepStart(3, 202, 'specialists/other'),
      stepEv(4, 202, 'specialists/other', 'failed'),
      stepStart(5, 203, 'workflow/heal-plan'),
      stepEv(6, 203, 'workflow/heal-plan', 'succeeded'),
    ];
    const items = stepItems(mk(events));
    // other 失败是旁支不阻断：heal-fail 仍折叠进 heal-succ；other 自身无后继成功=保留
    expect(items).toHaveLength(2);
    expect(items[0].node.step.status).toBe('failed');
    expect(items[0].node.retries).toBeUndefined();
    expect(items[1].node.step.status).toBe('succeeded');
    expect(items[1].node.retries?.count).toBe(1);
  });

  it('轮界断链（批次二百追加二）：跨轮的同名失败不折叠、错误不跨轮归属', () => {
    // 轮 1：heal-plan 失败；轮 2（新用户输入+意图卡）：heal-plan 成功——不是重试
    const userMsg = (id: number, text: string) =>
      ({ id, type: 'user_input', payload: { text } }) as unknown as WireEvent;
    const intent = (id: number) =>
      ({ id, type: 'intent_routed', payload: { target: 'platform/generalist' } }) as unknown as WireEvent;
    const events = [
      stepStart(1, 301, 'workflow/heal-plan'),
      stepEv(2, 301, 'workflow/heal-plan', 'failed'),
      userMsg(3, '先不聊这个了'),
      intent(4),
      stepStart(5, 302, 'workflow/heal-plan'),
      stepEv(6, 302, 'workflow/heal-plan', 'succeeded'),
    ];
    const items = stepItems(mk(events));
    expect(items).toHaveLength(2); // 两轮各自成卡，失败不折叠
    expect(items[0].node.step.status).toBe('failed');
    expect(items[0].node.retries).toBeUndefined();
    expect(items[1].node.step.status).toBe('succeeded');
    expect(items[1].node.retries).toBeUndefined();
  });

  it('同轮折叠不受影响：失败+成功间无轮界项照常折叠', () => {
    const userMsg = (id: number, text: string) =>
      ({ id, type: 'user_input', payload: { text } }) as unknown as WireEvent;
    const events = [
      userMsg(0, '修一下'),
      stepStart(1, 311, 'workflow/heal-plan'),
      stepEv(2, 311, 'workflow/heal-plan', 'failed'),
      stepStart(3, 312, 'workflow/heal-plan'),
      stepEv(4, 312, 'workflow/heal-plan', 'succeeded'),
    ];
    const items = stepItems(mk(events));
    expect(items).toHaveLength(1);
    expect(items[0].node.retries?.count).toBe(1);
  });
});

// ── 操作审计行聚合（批次一百五十七）：连续 auto_proceed 合并带工具计数汇总 ──
describe('aggregateAuditNotices（经 buildTimeline）', () => {
  const audit = (id: number, tool: string) => ({
    id,
    type: 'operation_audited',
    level: 'info',
    session_id: 's1',
    occurred_at: '2026-01-01T00:00:00Z',
    payload: { op_type: 'tool_call', tool, verdict: 'auto_proceed', rule_id: 'readonly_allowlist', reason: '白名单内只读采集工具' },
  });

  it('连续 5 条 auto_proceed 合并为一条计数汇总', () => {
    const items = buildTimeline(session, [], [
      ev(audit(1, 'get_performance_snapshot')),
      ev(audit(2, 'get_system_inventory')),
      ev(audit(3, 'get_performance_snapshot')),
      ev(audit(4, 'get_hardware_inventory')),
      ev(audit(5, 'get_performance_snapshot')),
    ], {}, null);
    expect(items).toHaveLength(1);
    expect(items[0].kind).toBe('notice');
    if (items[0].kind !== 'notice') return;
    expect(items[0].subtle).toBe(true);
    expect(items[0].text).toContain('5 次工具调用全部自动放行（readonly_allowlist）');
    expect(items[0].text).toContain('get_performance_snapshot×3');
    expect(items[0].text).toContain('get_system_inventory');
  });

  it('deny 独立显形不并入；单条 auto 不合并保持原粒度', () => {
    const deny = {
      id: 2, type: 'operation_audited', level: 'warn', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z',
      payload: { op_type: 'tool_call', tool: 'run_approved_command', verdict: 'need_human', rule_id: 'mutating_gate', reason: '变更类' },
    };
    const items = buildTimeline(session, [], [
      ev(audit(1, 'get_processes')),
      ev(deny as WireEvent),
      ev(audit(3, 'get_logs')),
    ], {}, null);
    expect(items).toHaveLength(3); // deny 隔断两侧 auto 单条，各自原样
    expect(items.every((i) => i.kind === 'notice')).toBe(true);
    expect(items.some((i) => i.kind === 'notice' && i.text.includes('升级人审'))).toBe(true);
    expect(items.some((i) => i.kind === 'notice' && i.text.includes('次工具调用'))).toBe(false);
  });
});

// ── 二百一十一：REST 回填事件缺 occurred_at 根治回归 ──
// 实弹 sess-1007-k5sfsw2x：format=json 下发 model.Event 序列化形（时间字段 created_at），
// buildRounds 全靠 occurred_at 归并轮次 → 收尾事件堆到循环尾结算 → 尾轮（含待审批卡）
// 被首轮旧 closer 按「已完成」折叠。三层修复各钉一测。
import { normalizeWireEvent } from './wireEvent';

// REST 回填形：只有 created_at，无 occurred_at（服务端修复前的真实线形态）。
function restShape(
  id: number,
  type: string,
  createdAt: string,
  payload?: Record<string, unknown>,
  stepId?: number,
): WireEvent {
  return {
    id, type, level: 'info', session_id: session.session_id, payload,
    ...(stepId !== undefined ? { step_id: stepId } : {}),
    created_at: createdAt,
  } as WireEvent;
}

describe('normalizeWireEvent（二百一十一）', () => {
  it('REST 形（只有 created_at）补 occurred_at；SSE 形原样透传；双字段齐 occurred_at 优先', () => {
    const backfilled = normalizeWireEvent(restShape(1, 'user_input', '2026-01-01T00:00:01Z', { text: '查' }));
    expect(backfilled.occurred_at).toBe('2026-01-01T00:00:01Z');

    const sse = normalizeWireEvent(ev({ id: 2, type: 'text', occurred_at: '2026-01-02T00:00:00Z' }));
    expect(sse.occurred_at).toBe('2026-01-02T00:00:00Z');

    const both = normalizeWireEvent({
      ...restShape(3, 'text', '2026-01-03T00:00:00Z'),
      occurred_at: '2026-01-03T01:00:00Z',
    } as WireEvent);
    expect(both.occurred_at).toBe('2026-01-03T01:00:00Z');
  });
});

describe('buildRounds 待审批组折叠防御（二百一十一）', () => {
  const approvalView: ApprovalView = {
    approval_id: 'a1',
    case_id: 'c1',
    session_id: 's1',
    status: 'pending',
    request_type: 'upgrade',
    risk_level: 4,
    decision_note: '',
    llm_risk_assessment: '',
    plan_report: '## 方案',
    expires_at: '2026-01-01T01:00:00Z',
    decided_by: '',
    created_at: '2026-01-01T00:08:00Z',
  };
  // 两轮会话：首轮收尾（succeeded，带一个工作步骤）+ 尾轮审批提请（waiting_approval
  // 会话的真实形态）。
  const roundEvents = (normalize: (e: WireEvent) => WireEvent): WireEvent[] =>
    [
      restShape(1, 'user_input', '2026-01-01T00:00:01Z', { text: '评估' }),
      restShape(2, 'session_created', '2026-01-01T00:00:02Z', { entry: 'incident' }),
      restShape(3, 'step_started', '2026-01-01T00:00:10Z', { depth: 1, agent: 'platform/generalist' }, 11),
      restShape(4, 'session_finished', '2026-01-01T00:05:00Z', { status: 'succeeded' }),
      restShape(5, 'user_input', '2026-01-01T00:06:00Z', { text: '按建议执行' }),
      restShape(6, 'session_created', '2026-01-01T00:06:01Z', { entry: 'incident' }),
      restShape(7, 'approval_requested', '2026-01-01T00:08:00Z', { approval_id: 'a1' }),
    ].map(normalize);
  const roundSteps = (): StepView[] => [{ ...step(11, 'succeeded', 'platform/generalist'), started_at: '2026-01-01T00:00:10Z' }];
  const waiting = { ...session, status: 'waiting_approval' as const };

  it('回归：回填形事件经归一化后轮次正确闭合，尾轮审批卡留在 live 组', () => {
    const evs = roundEvents(normalizeWireEvent);
    const items = buildTimeline(waiting, roundSteps(), evs, { a1: approvalView }, null);
    const segs = buildRounds(items, evs.filter((e) => e.type === 'session_finished'));
    const tail = segs[segs.length - 1];
    expect(tail.kind).toBe('group');
    expect(tail.collapsible).toBe(false);
    expect((tail.items ?? []).some((it) => it.kind === 'approval')).toBe(true);
    // 首轮组正常闭合可折叠（归并恢复后既有行为不回归）
    const first = segs.find((s) => s.kind === 'group' && s.status === 'succeeded');
    expect(first?.collapsible).toBe(true);
  });

  it('防御纵深：时间归并失效（无归一化）时，含待审批卡的组也不得默认折叠', () => {
    const evs = roundEvents((e) => e);
    const items = buildTimeline(waiting, [], evs, { a1: approvalView }, null);
    const segs = buildRounds(items, evs.filter((e) => e.type === 'session_finished'));
    for (const seg of segs) {
      if (seg.kind !== 'group') continue;
      const hasPending = (seg.items ?? []).some(
        (it) => it.kind === 'approval' && it.approval.status === 'pending',
      );
      if (hasPending) expect(seg.collapsible).toBe(false);
    }
    // 尾轮组（含审批卡）必须可渲染展开态：不能落进 roundSummaryItem 摘要
    const tail = segs[segs.length - 1];
    expect((tail.items ?? []).some((it) => it.kind === 'approval')).toBe(true);
  });

  // ── 批次二百一十五：续跑起点正名 + 通用轨流程壳合并 + 中断措辞软化 ──

  it('续跑复活的 session_created 标 continued：首个=会话起点，其后=续跑起点', () => {
    const events = [
      ev({ id: 1, type: 'session_created', payload: { entry: 'incident', host: 'localhost' } }),
      ev({ id: 2, type: 'step_started', step_id: 9, payload: { agent: 'platform/generalist' } }),
      ev({ id: 3, type: 'user_input', payload: { text: '继续' } }),
      ev({ id: 4, type: 'session_created', payload: { entry: 'incident', host: 'localhost' } }),
    ];
    const items = buildTimeline(session, [], events, {}, null);
    const starts = items.filter((it) => it.kind === 'session-start');
    expect(starts).toHaveLength(2);
    expect(starts[0].continued).toBeFalsy();
    expect(starts[1].continued).toBe(true);
  });

  it('通用轨流程壳合并：零观测母环节（顾问追问）并入紧邻同 slug 子环节（追问直答），置信度/证据搬运', () => {
    const shell = step(10, 'succeeded', 'platform/generalist');
    const child = { ...step(11, 'succeeded', 'platform/generalist'), parent_step_id: 10, depth: 2 };
    const events = [
      ev({ id: 1, type: 'session_created', payload: { host: 'localhost' } }),
      ev({ id: 2, type: 'step_started', step_id: 10, payload: { agent: 'platform/generalist', label: '顾问追问' } }),
      ev({ id: 3, type: 'step_started', step_id: 11, payload: { agent: 'platform/generalist', depth: 2, label: '追问直答' } }),
      ev({ id: 4, type: 'step_finished', step_id: 11, payload: { status: 'succeeded' } }),
      ev({ id: 5, type: 'report_validated', step_id: 10, payload: { confidence: 'low', evidence: 1 } }),
    ];
    const items = buildTimeline(session, [shell, child], events, {}, null);
    const stepItems = items.filter((it) => it.kind === 'step');
    // 壳不单独成卡：只剩子环节卡（不再两张同貌顾问并列）
    expect(stepItems).toHaveLength(1);
    expect(stepItems[0].node.step.id).toBe(11);
    // report_validated 挂在母环节 sid 上的质量标记搬运到子卡
    expect(stepItems[0].node.confidence).toBe('low');
    expect(stepItems[0].node.evidenceCount).toBe(1);
  });

  it('壳合并守卫：parent_step_id 不匹配（不同流程的相邻卡）不合并', () => {
    const shell = step(10, 'succeeded', 'platform/generalist');
    const unrelated = { ...step(11, 'succeeded', 'platform/generalist'), parent_step_id: 999, depth: 2 };
    const events = [
      ev({ id: 1, type: 'session_created', payload: { host: 'localhost' } }),
      ev({ id: 2, type: 'step_started', step_id: 10, payload: { agent: 'platform/generalist' } }),
      ev({ id: 3, type: 'step_started', step_id: 11, payload: { agent: 'platform/generalist', depth: 2 } }),
    ];
    const items = buildTimeline(session, [shell, unrelated], events, {}, null);
    const stepItems = items.filter((it) => it.kind === 'step');
    expect(stepItems).toHaveLength(2);
  });

  it('编排中断占位收尾措辞软化：interrupted 载荷不称「报告违约」；协议违约保持原话术', () => {
    const events = [
      ev({ id: 1, type: 'session_created', payload: { host: 'localhost' } }),
      ev({ id: 2, type: 'report_violation', payload: { error: '环节被中断（用户取消）', interrupted: true, reason: '用户取消' } }),
      ev({ id: 3, type: 'report_violation', payload: { error: '输出不合协议' } }),
    ];
    const items = buildTimeline(session, [], events, {}, null);
    const notices = items.filter((it) => it.kind === 'notice');
    const interrupted = notices.find((it) => it.text.includes('用户取消'));
    expect(interrupted?.text).toBe('环节中断（用户取消）：本轮以占位报告收尾，无实际产出');
    expect(interrupted?.subtle).toBe(true);
    const violation = notices.find((it) => it.text.startsWith('报告违约'));
    expect(violation?.text).toContain('输出不合协议');
    expect(violation?.subtle).toBe(false);
  });
});

describe('buildTimeline 历史轮结论（round-report，二百一十八）', () => {
  const done: SessionView = { ...session, status: 'succeeded' };
  const reported = (id: number, conclusion: string): StepView => ({
    ...step(id),
    report: JSON.stringify({ conclusion }),
  });

  it('多轮终态：非最新报告轮在其 step 项后插入 round-report，最新轮留给尾卡不重复', () => {
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 1, payload: { depth: 1, agent: 'specialists/diag' } }),
      ev({ id: 2, type: 'session_finished', payload: { status: 'succeeded' } }),
      ev({ id: 3, type: 'step_started', step_id: 2, payload: { depth: 1, agent: 'specialists/diag' } }),
    ];
    const items = buildTimeline(done, [reported(1, '第一轮结论'), reported(2, '第二轮结论')], events, {}, '# 最新轮报告');
    expect(items.map((i) => i.kind)).toEqual(['step', 'round-report', 'step', 'report']);
    const rr = items[1];
    expect(rr.kind === 'round-report' && rr.stepId).toBe(1);
    expect(rr.kind === 'round-report' && rr.raw).toContain('第一轮结论');
  });

  it('运行中会话：上一报告轮出 round-report（尾卡已被 session_created 作废，无覆盖者）', () => {
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 1, payload: { depth: 1, agent: 'specialists/diag' } }),
      ev({ id: 2, type: 'session_finished', payload: { status: 'succeeded' } }),
      ev({ id: 3, type: 'session_created', payload: {} }),
      ev({ id: 4, type: 'step_started', step_id: 2, payload: { depth: 1, agent: 'specialists/diag' } }),
    ];
    const s2 = step(2, 'running'); // 当前轮尚无报告
    const items = buildTimeline(session, [reported(1, '上一轮结论'), s2], events, {}, null);
    expect(items.map((i) => i.kind)).toEqual(['step', 'round-report', 'session-start', 'step']);
  });

  it('通用壳+子卡：round-report 落在子环节块之后，母子仍紧邻（二百一十五壳合并不回归）', () => {
    const shell: StepView = { ...reported(1, '直答结论'), agent_slug: 'platform/generalist' };
    const child: StepView = { ...step(2, 'succeeded', 'platform/generalist'), parent_step_id: 1, depth: 2 };
    const events = [
      ev({ id: 1, type: 'step_started', step_id: 1, payload: { depth: 1, agent: 'platform/generalist' } }),
      ev({ id: 2, type: 'step_started', step_id: 2, payload: { depth: 2, agent: 'platform/generalist' } }),
    ];
    const items = buildTimeline(session, [shell, child], events, {}, null);
    // 壳被 mergeGeneralistShells 丢弃（母子紧邻未被插入破坏）→ 子卡 + 结论卡
    expect(items.map((i) => i.kind)).toEqual(['step', 'round-report']);
  });

  it('单报告轮终态会话不出 round-report（尾卡已覆盖，防同文双卡）', () => {
    const events = [ev({ id: 1, type: 'step_started', step_id: 1, payload: { depth: 1, agent: 'specialists/diag' } })];
    const items = buildTimeline(done, [reported(1, '唯一轮结论')], events, {}, '# 报告');
    expect(items.map((i) => i.kind)).toEqual(['step', 'report']);
  });
});

// ── 批次二百四十一：intent track 透传 + spawn 生命周期配对 ──

describe('buildTimeline intent track（批 196 字段批 241 消费）', () => {
  const intent = (items: ReturnType<typeof buildTimeline>) =>
    items.filter((i): i is Extract<TimelineItem, { kind: 'intent' }> => i.kind === 'intent');

  it('payload.track 有值透传、缺失/空串为 undefined', () => {
    const [gen] = intent(
      buildTimeline(session, [], [ev({ id: 1, type: 'intent_routed', payload: { target: 'platform/generalist', track: 'general' } })], {}, null),
    );
    expect(gen.track).toBe('general');
    const [det] = intent(
      buildTimeline(session, [], [ev({ id: 1, type: 'intent_routed', payload: { target: 'workflow/system-patrol', track: 'deterministic' } })], {}, null),
    );
    expect(det.track).toBe('deterministic');
    const [none] = intent(
      buildTimeline(session, [], [ev({ id: 1, type: 'intent_routed', payload: { target: 'specialists/diag', track: '' } })], {}, null),
    );
    expect(none.track).toBeUndefined();
    const [legacy] = intent(
      buildTimeline(session, [], [ev({ id: 1, type: 'intent_routed', payload: { target: 'specialists/diag' } })], {}, null),
    );
    expect(legacy.track).toBeUndefined();
  });
});

describe('buildTimeline spawn 生命周期（批 241 R4 笼子四）', () => {
  const spawns = (items: ReturnType<typeof buildTimeline>) =>
    items.filter((i): i is Extract<TimelineItem, { kind: 'spawn' }> => i.kind === 'spawn');

  const started = (id: number, spawnId: string, extra: Record<string, unknown> = {}) =>
    ev({
      id,
      type: 'spawn_started',
      step_id: 42,
      payload: {
        spawn_id: spawnId,
        caller: 'platform/generalist',
        target: 'specialists/memory-analysis',
        mode: 'single',
        detail: '查该主机内存水位',
        host: 'localhost',
        ...extra,
      },
    });
  const finished = (id: number, spawnId: string, extra: Record<string, unknown> = {}) =>
    ev({
      id,
      type: 'spawn_finished',
      step_id: 42,
      payload: { spawn_id: spawnId, caller: 'platform/generalist', target: 'specialists/memory-analysis', mode: 'single', status: 'ok', latency_ms: 12300, ...extra },
    });

  it('started 建进行卡，同 spawn_id finished 配对收口（状态/耗时回填，卡不重复）', () => {
    const items = spawns(buildTimeline(session, [], [started(1, 'sp-a'), finished(2, 'sp-a')], {}, null));
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({
      spawnId: 'sp-a',
      caller: 'platform/generalist',
      target: 'specialists/memory-analysis',
      mode: 'single',
      detail: '查该主机内存水位',
      host: 'localhost',
      running: false,
      status: 'ok',
      latencyMs: 12300,
    });
  });

  it('多路并行各自配对互不串卡；一路 error 终态带错误文本', () => {
    const items = spawns(
      buildTimeline(
        session,
        [],
        [
          started(1, 'sp-1', { mode: 'explore', target: 'platform/explore', detail: '站内可行性' }),
          started(2, 'sp-2', { mode: 'explore', target: 'platform/explore', detail: '外部替代' }),
          finished(3, 'sp-2', { mode: 'explore', target: 'platform/explore', status: 'error', error: '派工超时' }),
          finished(4, 'sp-1', { mode: 'explore', target: 'platform/explore', status: 'ok' }),
        ],
        {},
        null,
      ),
    );
    expect(items.map((i) => i.spawnId)).toEqual(['sp-1', 'sp-2']);
    expect(items[0]).toMatchObject({ running: false, status: 'ok' });
    expect('error' in items[0] ? items[0].error : '').toBe(''); // ok 路不携带错误文本（缺键=未设置）
    expect(items[1]).toMatchObject({ running: false, status: 'error', error: '派工超时' });
  });

  it('未收口保持 running；孤儿 finished 不静默吞卡（按终态显形）', () => {
    const open = spawns(buildTimeline(session, [], [started(1, 'sp-x')], {}, null));
    expect(open[0].running).toBe(true);
    const orphan = spawns(buildTimeline(session, [], [finished(1, 'sp-y', { status: 'timeout' })], {}, null));
    expect(orphan).toHaveLength(1);
    expect(orphan[0]).toMatchObject({ running: false, status: 'timeout', detail: '' });
  });
});

describe('轮次括号显形（批三百零一）', () => {
  it('turn_started/turn_ended 渲染为 notice（此前 default 静默丢弃）', () => {
    const items = buildTimeline(
      session,
      [],
      [
        ev({ id: 1, type: 'turn_started', payload: { entry: 'incident' } }),
        ev({ id: 2, type: 'turn_ended', payload: { status: 'succeeded', closed_by: 'loop' } }),
      ],
      {},
      null,
    );
    const notices = items.filter((i) => i.kind === 'notice') as Array<{ kind: 'notice'; text: string; subtle: boolean }>;
    expect(notices.length).toBe(2);
    expect(notices[0].text).toContain('轮次开始');
    expect(notices[1].text).toContain('轮次收口');
    expect(notices[0].subtle).toBe(true); // 开括号低噪
  });
});
