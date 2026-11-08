// sessionStore.applyEvent 直测：事件追加与去重 / llm_usage 账本增量累计 / 事件窗口上限 /
// REST 详情与 SSE 回放的用量竞态（服务端汇总与事件账本分账，展示取 max 不相加）。
import { describe, expect, it, vi } from 'vitest';
import * as reportsApi from '../api/reports';
import * as sessionsApi from '../api/sessions';
import * as approvalsApi from '../api/approvals';
import { liveReportText, useSessionStore } from './sessionStore';
import { displayUsage, sessionUsageTally } from '../utils/usage';
import { emptyMetrics } from '../runtime/projections';
import type { ApprovalView, SessionDetailView, SessionView } from '../types/api';
import type { WireEvent } from '../types/domain';

vi.mock('../api/sessions', () => ({
  getSession: vi.fn(),
  listSessions: vi.fn(),
}));

vi.mock('../api/reports', () => ({
  getCaseReport: vi.fn(),
}));

vi.mock('../api/approvals', () => ({
  getApproval: vi.fn(),
}));

function ev(init: Partial<WireEvent> & { id: number; type: string }): WireEvent {
  return { level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z', ...init };
}

function detail(over: Partial<SessionView>): SessionDetailView {
  return {
    session: {
      session_id: 's1', case_id: 'c1', owner: '', entry: '', host: '', status: 'running',
      current_step: '', title: '', final_report: '', trace_id: '',
      prompt_tokens: 0, completion_tokens: 0, llm_calls: 0, cost_usd: 0,
      pinned_expert: '', policy_mode: '', thinking: '', auto_continues: 0,
      goal_status: '', goal_iteration: 0, cluster: '', goal_next_action: '',
      memory_summary: '', memory_pendings: 0, conv_mode: '', custom_instruction: '',
      target_pending: false, pending_question: '', pending_options: '',
      ...over,
    },
    steps: [],
  };
}

function reset(): void {
  useSessionStore.setState({
    selectedId: 's1',
    session: null,
    steps: [],
    events: [],
    approvals: {},
    report: null,
    reportDeltas: null,
    connected: false,
    detailError: false,
    awaitingReply: false,
    metrics: emptyMetrics(),
    serverUsage: null,
    unknownKinds: {},
    reportView: 'full',
    eventsDropped: 0,
  });
}

function flushMicrotasks(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

describe('sessionStore.applyEvent', () => {
  it('事件尾部追加，llm_usage 同帧增量累计账本', () => {
    reset();
    const s = useSessionStore.getState();
    s.applyEvent(ev({ id: 1, type: 'reasoning', payload: { agent: 'a', text: '想一下' } }));
    s.applyEvent(ev({ id: 2, type: 'llm_usage', payload: { agent: 'a', prompt_tokens: 100, completion_tokens: 10, cost_usd: 0.001 } }));
    const st = useSessionStore.getState();
    expect(st.events.map((e) => e.id)).toEqual([1, 2]);
    expect(st.metrics.usage.llmCalls).toBe(1);
    expect(st.metrics.usage.promptTokens).toBe(100);
    expect(st.metrics.usage.costUsd).toBeCloseTo(0.001, 10);
    expect(st.metrics.usage.byAgent['a']).toEqual({ prompt: 100, completion: 10, calls: 1, cached: 0, reasoning: 0, costUsd: 0.001, unpricedCalls: 0 });
  });

  it('重复帧幂等：事件不重复入列，账本不重复计费', () => {
    reset();
    const s = useSessionStore.getState();
    const e = ev({ id: 7, type: 'llm_usage', payload: { agent: 'a', prompt_tokens: 50, completion_tokens: 5 } });
    s.applyEvent(e);
    s.applyEvent(e); // SSE 重连回放同帧
    const st = useSessionStore.getState();
    expect(st.events).toHaveLength(1);
    expect(st.metrics.usage.llmCalls).toBe(1);
    expect(st.metrics.usage.promptTokens).toBe(50);
  });

  it('事件窗口上限：超出 MAX_EVENTS 丢最老事件，账本累计不受影响', () => {
    reset();
    // 上限常量未导出，以行为验证——灌 1200 条，事件数收敛且账本记满 1200 次
    const s = useSessionStore.getState();
    for (let i = 1; i <= 1200; i++) {
      s.applyEvent(ev({ id: i, type: 'llm_usage', payload: { agent: 'a', prompt_tokens: 1, completion_tokens: 0 } }));
    }
    const st = useSessionStore.getState();
    expect(st.events.length).toBeLessThanOrEqual(1000);
    expect(st.events[0].id).toBeGreaterThan(1); // 最老的已被挤掉
    expect(st.metrics.usage.llmCalls).toBe(1200); // 账本与事件窗口解耦
    expect(st.metrics.usage.promptTokens).toBe(1200);
  });

  it('窗口截断豁免轮次锚点：user_input/session_created 不随头部裁剪丢失（多轮气泡依赖）', () => {
    reset();
    const s = useSessionStore.getState();
    // 第 1 轮锚点 + 大量观测事件把它挤到窗口外
    s.applyEvent(ev({ id: 1, type: 'user_input', payload: { text: '第一轮提问' } }));
    s.applyEvent(ev({ id: 2, type: 'session_created', payload: { entry: 'incident' } }));
    for (let i = 3; i <= 1200; i++) {
      s.applyEvent(ev({ id: i, type: 'tool_result', payload: { result: 'x' } }));
    }
    const st = useSessionStore.getState();
    const anchors = st.events.filter((e) => e.type === 'user_input' || e.type === 'session_created');
    expect(anchors.map((e) => e.id)).toEqual([1, 2]); // 被裁段的锚点保序保留
    expect(st.events.some((e) => e.id === 3)).toBe(false); // 普通事件仍正常裁剪
    expect(st.events.length).toBeLessThanOrEqual(1000 + anchors.length);
  });

  it('截断计数透出（二百二十二诚实性）：eventsDropped 只计真实离窗帧，锚点重拼不多计；切会话清零', () => {
    reset();
    const s = useSessionStore.getState();
    for (let i = 1; i <= 1200; i++) {
      s.applyEvent(ev({ id: i, type: 'tool_result', payload: { result: 'x' } }));
    }
    const st = useSessionStore.getState();
    // 无锚点豁免：窗长 1000，累计 1200 → 恰好 200 条真被裁
    expect(st.eventsDropped).toBe(200);
    expect(st.events.length).toBe(1000);
    // 锚点被裁段反复重拼：重拼回窗≠丢弃，不重复累计
    reset();
    const s2 = useSessionStore.getState();
    s2.applyEvent(ev({ id: 1, type: 'user_input', payload: { text: '锚点' } }));
    for (let i = 2; i <= 1100; i++) {
      s2.applyEvent(ev({ id: i, type: 'tool_result', payload: { result: 'x' } }));
    }
    const st2 = useSessionStore.getState();
    expect(st2.events.some((e) => e.id === 1)).toBe(true); // 锚点在窗内（重拼保序）
    expect(st2.eventsDropped).toBe(1100 - st2.events.length); // 累计收到-窗内现存
    // 切会话清零（clearSelected：同款重置语义，selectSession 会触发未打桩的详情拉取）
    s2.clearSelected();
    expect(useSessionStore.getState().eventsDropped).toBe(0);
  });

  it('applyEvent 会话守卫：非当前选中会话的事件帧整帧丢弃（切会话瞬间旧帧晚到不串台）', () => {
    reset();
    const s = useSessionStore.getState();
    s.applyEvent(ev({ id: 1, type: 'user_input', payload: { text: '本会话' } }));
    s.applyEvent({ id: 2, type: 'user_input', level: 'info', session_id: 'OTHER', occurred_at: '2026-01-01T00:00:00Z', payload: { text: '别会话' } });
    const st = useSessionStore.getState();
    expect(st.events).toHaveLength(1);
    expect(st.events[0].id).toBe(1);
  });

  it('用量竞态回归：REST 详情先并入服务端汇总，SSE 全量回放不得再叠一遍（实弹 2× 翻倍）', async () => {
    vi.mocked(sessionsApi.getSession).mockResolvedValue(
      detail({ prompt_tokens: 25600, completion_tokens: 400, llm_calls: 16, cost_usd: 0.03 }),
    );
    reset();
    await useSessionStore.getState().selectSession('s1');
    await flushMicrotasks(); // 详情回包 → serverUsage 采纳服务端汇总

    // SSE 从 after=0 全量回放 16 条 llm_usage（打开已结束会话的固定路径）
    const s = useSessionStore.getState();
    for (let i = 1; i <= 16; i++) {
      s.applyEvent(ev({ id: i, type: 'llm_usage', payload: { agent: 'a', prompt_tokens: 1600, completion_tokens: 25 } }));
    }
    const st = useSessionStore.getState();
    expect(st.serverUsage?.llmCalls).toBe(16); // 服务端账本独立存在
    expect(st.metrics.usage.llmCalls).toBe(16); // 事件账本只记事件本身，不得叠上服务端汇总
    const shown = displayUsage(st.metrics.usage, st.serverUsage);
    expect(shown.llmCalls).toBe(16); // TokenBar 展示值：修复前为 32
    expect(shown.promptTokens).toBe(25600);
  });

  it('切换会话重置双账本', async () => {
    vi.mocked(sessionsApi.getSession).mockResolvedValue(
      detail({ prompt_tokens: 100, completion_tokens: 10, llm_calls: 1 }),
    );
    reset();
    useSessionStore.setState({
      metrics: { usage: sessionUsageTally(detail({}).session), latencyMs: 0 },
      serverUsage: sessionUsageTally(detail({}).session),
    });
    await useSessionStore.getState().selectSession('s2'); // 真切换（同 id 走幂等分支不重置）
    await flushMicrotasks();
    const st = useSessionStore.getState();
    expect(st.metrics.usage.llmCalls).toBe(0); // 事件账本清空后由回放重建
    expect(st.serverUsage?.llmCalls).toBe(1); // 服务端账本来自新详情
  });
});

// 同 id 重选幂等（sess-1030 实弹）：深链 mount/StrictMode 双击效、侧栏重点击、openSession
// 回跳都会对当前会话再打一发 selectSession。若按切换处理：connected 被踩 false 而
// useSessionEvents 依赖（sessionID/reconnectTick）不变不重连 → 芯片永卡「连接断开 ·
// 立即重连」（SSE 流仍在推，连接态与真实连接矛盾，reconnectCount 归零无重试痕迹）；
// 事件窗被清且游标不重放 → 时间线静默丢帧。
describe('sessionStore 同 id 重选幂等', () => {
  it('同 id 重选不重置连接态/事件账本/报告，仅重拉详情', async () => {
    vi.mocked(sessionsApi.getSession).mockResolvedValue(detail({}));
    reset();
    useSessionStore.setState({
      connected: true,
      events: [ev({ id: 5, type: 'user_input', payload: { text: 'x' } })],
      report: '旧报告',
    });
    useSessionStore.getState().selectSession('s1'); // reset 已选 s1：同 id 重入
    const st = useSessionStore.getState();
    expect(st.connected).toBe(true); // 修复前 false → 芯片永卡断开（判据主量）
    expect(st.events.map((e) => e.id)).toEqual([5]); // 事件窗不清（清了游标不重放=永久丢）
    expect(st.report).toBe('旧报告'); // 报告不清（防「正在生成…」占位闪现）
    await flushMicrotasks();
    expect(useSessionStore.getState().session?.session_id).toBe('s1'); // 详情仍重拉（幂等≠死锁）
  });

  it('同 id 重选在详情失败态下等价 retryDetail：同步清错并重拉', async () => {
    vi.mocked(sessionsApi.getSession).mockRejectedValueOnce(new Error('server down'));
    reset();
    useSessionStore.getState().selectSession('s1');
    await flushMicrotasks();
    expect(useSessionStore.getState().detailError).toBe(true);

    vi.mocked(sessionsApi.getSession).mockResolvedValueOnce(detail({}));
    useSessionStore.getState().selectSession('s1'); // 同 id 重入=重试语义
    expect(useSessionStore.getState().detailError).toBe(false); // 同步清错（既有契约）
    await flushMicrotasks();
    expect(useSessionStore.getState().session?.session_id).toBe('s1');
  });

  it('换会话仍全量重置：连接态/事件窗/报告清空', async () => {
    vi.mocked(sessionsApi.getSession).mockResolvedValue(detail({}));
    reset();
    useSessionStore.setState({
      connected: true,
      events: [ev({ id: 5, type: 'user_input', payload: { text: 'x' } })],
      report: '旧报告',
    });
    useSessionStore.getState().selectSession('s2');
    const st = useSessionStore.getState();
    expect(st.connected).toBe(false);
    expect(st.events).toEqual([]);
    expect(st.report).toBeNull();
  });
});

describe('sessionStore 详情拉取失败态', () => {
  it('详情拉取失败落 detailError，重试成功清除（修复前永远转圈无出口）', async () => {
    vi.mocked(sessionsApi.getSession).mockRejectedValueOnce(new Error('server down'));
    reset();
    useSessionStore.getState().selectSession('s1');
    await flushMicrotasks();
    expect(useSessionStore.getState().detailError).toBe(true);
    expect(useSessionStore.getState().session).toBeNull();

    vi.mocked(sessionsApi.getSession).mockResolvedValueOnce(detail({}));
    useSessionStore.getState().retryDetail();
    await flushMicrotasks();
    const st = useSessionStore.getState();
    expect(st.detailError).toBe(false);
    expect(st.session?.session_id).toBe('s1');
  });

  it('切换会话重置错误态：上一会话的失败不污染下一个', async () => {
    vi.mocked(sessionsApi.getSession).mockRejectedValueOnce(new Error('server down'));
    reset();
    useSessionStore.getState().selectSession('s1');
    await flushMicrotasks();
    expect(useSessionStore.getState().detailError).toBe(true);

    vi.mocked(sessionsApi.getSession).mockResolvedValueOnce(detail({}));
    useSessionStore.getState().selectSession('s1');
    expect(useSessionStore.getState().detailError).toBe(false);
    await flushMicrotasks();
  });
});

describe('sessionStore 等待响应态', () => {
  it('beginAwaitReply 置等待态并重拉详情（状态翻 created），session_created 到达解除', async () => {
    vi.mocked(sessionsApi.getSession).mockResolvedValue(detail({ status: 'created' }));
    reset();
    useSessionStore.getState().beginAwaitReply();
    expect(useSessionStore.getState().awaitingReply).toBe(true);
    await new Promise((r) => setTimeout(r, 260)); // refetchDetail 200ms 去抖
    expect(useSessionStore.getState().session?.status).toBe('created');

    useSessionStore.getState().applyEvent(ev({ id: 10, type: 'session_created', payload: {} }));
    expect(useSessionStore.getState().awaitingReply).toBe(false);
  });

  it('切换会话复位等待态', async () => {
    reset();
    useSessionStore.setState({ awaitingReply: true });
    vi.mocked(sessionsApi.getSession).mockResolvedValue(detail({}));
    useSessionStore.getState().selectSession('s2'); // 真切换（同 id 幂等不复位，深链双发不误清等待态）
    expect(useSessionStore.getState().awaitingReply).toBe(false);
  });
});

describe('sessionStore 接管轮终局防闪烁', () => {
  it('steered 终局不重拉详情（避免 cancelled 闪烁）；普通终局重拉', async () => {
    reset();
    vi.mocked(sessionsApi.getSession).mockResolvedValue(detail({ status: 'running' }));
    const before = vi.mocked(sessionsApi.getSession).mock.calls.length;
    useSessionStore.getState().applyEvent(ev({ id: 1, type: 'session_finished', payload: { status: 'cancelled', steered: true, continued: true } }));
    await new Promise((r) => setTimeout(r, 260)); // refetchDetail 200ms 去抖
    expect(vi.mocked(sessionsApi.getSession).mock.calls.length).toBe(before);
    useSessionStore.getState().applyEvent(ev({ id: 2, type: 'session_finished', payload: { status: 'cancelled' } }));
    await new Promise((r) => setTimeout(r, 260));
    expect(vi.mocked(sessionsApi.getSession).mock.calls.length).toBeGreaterThan(before);
  });
});

describe('sessionStore 报告增量流（SSE 真打字机）', () => {
  it('report_delta 按 seq 归并拼接，乱序到达不碎；非法 seq/缺 text 帧丢弃', () => {
    reset();
    useSessionStore.setState({ reportDeltas: null });
    const apply = (id: number, payload: Record<string, unknown>) =>
      useSessionStore.getState().applyEvent(ev({ id, type: 'report_delta', payload }));
    apply(10, { seq: 2, total: 3, text: '第二节' });
    apply(11, { seq: 1, total: 3, text: '第一节' });
    apply(12, { seq: 0, total: 3, text: '坏seq' }); // seq 非正整数
    apply(13, { seq: 3 }); // 缺 text
    const st = useSessionStore.getState();
    expect(liveReportText(st.reportDeltas)).toBe('第一节第二节');
    expect(liveReportText(null)).toBeNull();
  });

  it('权威报告到达（桶收口）后，迟到的 delta 不再入桶', () => {
    reset();
    useSessionStore.setState({ reportDeltas: { 1: 'a', 2: 'b' } });
    useSessionStore.setState({ report: 'ab', reportDeltas: null }); // fetchReport 成功分支同款收口
    useSessionStore.getState().applyEvent(ev({ id: 20, type: 'report_delta', payload: { seq: 3, total: 3, text: 'c' } }));
    expect(useSessionStore.getState().reportDeltas).toBeNull();
    expect(liveReportText(useSessionStore.getState().reportDeltas)).toBeNull();
  });

  it('session_created 新一轮作废实况报告桶（与 report 作废同刻）', () => {
    reset();
    useSessionStore.setState({ report: '旧报告', reportDeltas: { 1: '旧' } });
    useSessionStore.getState().applyEvent(ev({ id: 30, type: 'session_created' }));
    const st = useSessionStore.getState();
    expect(st.report).toBeNull();
    expect(st.reportDeltas).toBeNull();
  });
});

describe('sessionStore.setReportView', () => {
  it('档位切换按当前 succeeded 会话重拉（view 参数随档），新档到达才覆盖旧文', async () => {
    reset();
    vi.mocked(reportsApi.getCaseReport).mockResolvedValue('完整档文本');
    useSessionStore.setState({
      session: detail({ status: 'succeeded', case_id: 'c1' }).session,
      report: '完整档文本',
      reportView: 'full',
    });
    vi.mocked(reportsApi.getCaseReport).mockResolvedValue('摘要档文本');
    useSessionStore.getState().setReportView('summary');
    // 旧文原地保留：拉取在途时 report 不被清空（防「正在生成…」占位闪现）
    expect(useSessionStore.getState().report).toBe('完整档文本');
    await flushMicrotasks();
    const st = useSessionStore.getState();
    expect(st.reportView).toBe('summary');
    expect(st.report).toBe('摘要档文本');
    expect(vi.mocked(reportsApi.getCaseReport)).toHaveBeenLastCalledWith('c1', 'summary');
  });

  it('同档幂等不重拉；非 succeeded 会话不拉（无报告可分档）', async () => {
    reset();
    useSessionStore.setState({
      session: detail({ status: 'running', case_id: 'c1' }).session,
      reportView: 'full',
    });
    useSessionStore.getState().setReportView('full');
    expect(vi.mocked(reportsApi.getCaseReport)).not.toHaveBeenCalled();
    useSessionStore.getState().setReportView('summary');
    await flushMicrotasks();
    expect(vi.mocked(reportsApi.getCaseReport)).not.toHaveBeenCalled();
  });
});

describe('sessionStore.hydrateSnapshot 与未知桶（P2）', () => {
  const approval = (id: string, status = 'pending'): ApprovalView =>
    ({
      approval_id: id, case_id: 'c1', status, request_type: 'kill', risk_level: 1,
      decision_note: '', session_id: 's1', llm_risk_assessment: '', plan_report: '',
      expires_at: '2026-01-01T00:10:00Z', decided_by: '', created_at: '2026-01-01T00:00:00Z',
    }) as ApprovalView;

  const snap = (lastId: number, approvals: ApprovalView[] = []) => ({
    session: detail({ prompt_tokens: 30, llm_calls: 2 }).session,
    steps: [],
    approvals,
    last_event_id: lastId,
  });

  it('水合：审批直出、事件窗清空、未知桶清空、服务端账本按快照记账', () => {
    reset();
    useSessionStore.setState({ events: [ev({ id: 5, type: 'step_started' })], unknownKinds: { weird: 2 } });
    useSessionStore.getState().hydrateSnapshot(snap(42, [approval('ap-1')]));
    const st = useSessionStore.getState();
    expect(Object.keys(st.approvals)).toEqual(['ap-1']);
    // 旧回放窗口必须清空：快照给的是「此刻事实」，合并会出「同一轮两份」
    expect(st.events).toEqual([]);
    expect(st.unknownKinds).toEqual({});
    expect(st.serverUsage?.llmCalls).toBe(2);
    expect(st.selectedId).toBe('s1');
  });

  it('未知桶按 kind 聚合计数；词表内但未迁载荷的类型不算未知', () => {
    reset();
    const s = useSessionStore.getState();
    s.applyEvent(ev({ id: 1, type: 'brand_new_thing' }));
    s.applyEvent(ev({ id: 2, type: 'brand_new_thing' }));
    s.applyEvent(ev({ id: 3, type: 'brand_new_thing' }));
    // step_started 在词表（kinds.go 单源）里，只是 P1 没迁载荷 ⇒ **不得**进未知桶
    s.applyEvent(ev({ id: 4, type: 'step_started' }));
    expect(useSessionStore.getState().unknownKinds).toEqual({ brand_new_thing: 3 });
  });

  it('水合已带的审批单：approval_requested 不再拉；状态变化事件仍要拉', () => {
    reset();
    const getApproval = vi.mocked(approvalsApi.getApproval);
    getApproval.mockClear();
    getApproval.mockResolvedValue(approval('ap-1'));
    useSessionStore.getState().hydrateSnapshot(snap(42, [approval('ap-1')]));
    const s = useSessionStore.getState();
    s.applyEvent(ev({ id: 10, type: 'approval_requested', payload: { approval_id: 'ap-1' } }));
    expect(getApproval).not.toHaveBeenCalled();
    // decided 是**状态变化**，快照里的 pending 不可复用
    s.applyEvent(ev({ id: 11, type: 'approval_decided', payload: { approval_id: 'ap-1' } }));
    expect(getApproval).toHaveBeenCalledWith('ap-1');
  });
});
