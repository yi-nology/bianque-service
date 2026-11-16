// 流式增量桶（真流式）测试：分片按 seq 追加、乱序/重复帧防御、不入 events 数组、
// 权威整段快照吸收桶、切会话复位；buildThoughtStream 合成活卡（权威到达后让位）。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { useSessionStore, deltaKey } from './sessionStore';
import { buildThoughtStream } from '../runtime/projections/thought';
import { LiveOutputStream } from '../components/timeline/LiveOutputStream';
import type { WireEvent } from '../types/domain';

function deltaEv(id: number, kind: 'reasoning_delta' | 'text_delta', seq: number, text: string, stepId = 7, iteration = 1): WireEvent {
  return {
    id, type: kind, session_id: 's1', occurred_at: '2026-10-01T10:00:00Z',
    payload: { agent: 'specialists/io', iteration, seq, text }, step_id: stepId,
  } as unknown as WireEvent;
}

function fullEv(id: number, kind: 'reasoning' | 'text', text: string, stepId = 7, iteration = 1): WireEvent {
  return {
    id, type: kind, session_id: 's1', occurred_at: '2026-10-01T10:00:01Z',
    payload: { agent: 'specialists/io', iteration, text }, step_id: stepId,
  } as unknown as WireEvent;
}

function step(id: number, status = 'running') {
  return { id, agent_slug: 'specialists/io', status, started_at: '2026-10-01T10:00:00Z' };
}

describe('sessionStore 流式增量桶', () => {
  beforeEach(() => {
    useSessionStore.setState({ selectedId: 's1', session: null, events: [], deltas: {}, thinkSpans: {}, streamedLive: false, steps: [] });
  });
  afterEach(() => cleanup());

  it('分片按 seq 追加进桶，不进 events 数组', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'reasoning_delta', 1, '先想'));
    st.applyEvent(deltaEv(2, 'reasoning_delta', 2, '清楚'));
    const s = useSessionStore.getState();
    expect(s.deltas[deltaKey('reasoning', 7, 1)]?.text).toBe('先想清楚');
    expect(s.deltas[deltaKey('reasoning', 7, 1)]?.lastSeq).toBe(2);
    expect(s.events).toHaveLength(0);
  });

  it('重复/乱序 seq 帧丢弃', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'text_delta', 2, '第二片'));
    st.applyEvent(deltaEv(2, 'text_delta', 2, '重复'));
    st.applyEvent(deltaEv(3, 'text_delta', 1, '乱序'));
    expect(useSessionStore.getState().deltas[deltaKey('text', 7, 1)]?.text).toBe('第二片');
  });

  it('非法载荷（非整数 seq/空文本）忽略', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'text_delta', 0, 'x'));
    st.applyEvent(deltaEv(2, 'text_delta', 1.5, 'x'));
    st.applyEvent(deltaEv(3, 'text_delta', 3, ''));
    expect(useSessionStore.getState().deltas).toEqual({});
  });

  it('权威整段事件到达吸收同轮桶', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'reasoning_delta', 1, '生成中的思考'));
    st.applyEvent(fullEv(2, 'reasoning', '完整思考'));
    expect(useSessionStore.getState().deltas[deltaKey('reasoning', 7, 1)]).toBeUndefined();
  });

  it('不同轮次/类别桶互不干扰', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'text_delta', 1, 'r1', 7, 1));
    st.applyEvent(deltaEv(2, 'text_delta', 1, 'r2', 7, 2));
    st.applyEvent(deltaEv(3, 'reasoning_delta', 1, 'think', 7, 2));
    const d = useSessionStore.getState().deltas;
    expect(d[deltaKey('text', 7, 1)]?.text).toBe('r1');
    expect(d[deltaKey('text', 7, 2)]?.text).toBe('r2');
    expect(d[deltaKey('reasoning', 7, 2)]?.text).toBe('think');
  });

  it('streamedLive：text_delta 置位、reasoning_delta 不置位、session_created 复位', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'reasoning_delta', 1, '想'));
    expect(useSessionStore.getState().streamedLive).toBe(false);
    st.applyEvent(deltaEv(2, 'text_delta', 1, '答'));
    expect(useSessionStore.getState().streamedLive).toBe(true);
    useSessionStore.setState({
      session: { session_id: 's1', case_id: 'c1', status: 'created' } as never,
    });
    st.applyEvent({ id: 3, type: 'session_created', session_id: 's1', payload: {}, occurred_at: '' } as unknown as WireEvent);
    expect(useSessionStore.getState().streamedLive).toBe(false);
  });

  it('切会话复位桶', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'text_delta', 1, 'x'));
    useSessionStore.getState().selectSession('s2');
    expect(useSessionStore.getState().deltas).toEqual({});
    expect(useSessionStore.getState().thinkSpans).toEqual({});
  });

  // 思考窗记账（思维流耗时口径）：分片不入 events，首末片时刻只能在此落账——
  // 缺它则思维流三张卡共用整步起止，全显同一个「52.0s」（真机 sess-1009 实弹）。
  it('reasoning 分片落思考窗记账（首片/末片/片数/末片 id），text 分片不记', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'reasoning_delta', 1, '先想'));
    st.applyEvent(deltaEv(2, 'reasoning_delta', 2, '接着想'));
    st.applyEvent(deltaEv(3, 'text_delta', 1, '写正文'));
    const key = deltaKey('reasoning', 7, 1);
    const span = useSessionStore.getState().thinkSpans[key];
    expect(span?.count).toBe(2);
    expect(span?.lastId).toBe(2);
    expect(span?.first).toBe('2026-10-01T10:00:00Z');
    expect(useSessionStore.getState().thinkSpans[deltaKey('text', 7, 1)]).toBeUndefined();
    expect(useSessionStore.getState().events).toHaveLength(0); // 分片仍不入事件流
  });

  it('权威快照吸收文本桶后思考窗保留（回放仍要出耗时）', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'reasoning_delta', 1, '生成中的思考'));
    st.applyEvent(fullEv(2, 'reasoning', '完整思考'));
    expect(useSessionStore.getState().deltas[deltaKey('reasoning', 7, 1)]).toBeUndefined();
    expect(useSessionStore.getState().thinkSpans[deltaKey('reasoning', 7, 1)]?.count).toBe(1);
  });
});

describe('buildThoughtStream 真流式活卡', () => {
  // 上一个 describe 末例 selectSession('s2') 会留下选中态；applyEvent 有会话守卫，
  // 不复位则本组事件全被丢弃（items 空）。
  beforeEach(() => {
    useSessionStore.setState({ selectedId: 's1', session: null, events: [], deltas: {}, thinkSpans: {}, steps: [] });
  });

  it('未吸收的 reasoning 桶合成尾部活卡；权威到达后消失', () => {
    const steps = [step(7)] as never[];
    const deltas = { [deltaKey('reasoning', 7, 1)]: { text: '正在想', lastSeq: 1, agent: 'specialists/io' } };
    const live = buildThoughtStream([], steps, deltas);
    expect(live).toHaveLength(1);
    expect(live[0].live).toBe(true);
    expect(live[0].text).toBe('正在想');
    expect(live[0].key).toBe(`live:${deltaKey('reasoning', 7, 1)}`);

    // 权威到达 → 桶被 store 吸收，builder 只剩常规卡（此处直接以空桶断言让位语义）
    const done = buildThoughtStream([fullEv(1, 'reasoning', '完整思考')], steps, {});
    expect(done).toHaveLength(1);
    expect(done[0].live).toBeUndefined();
    expect(done[0].text).toBe('完整思考');
  });

  // 端到端（store 落账 → builder 出卡）：分片不入 events，思考窗只能经 thinkSpans 传下来。
  // 断的就是真机回归——缺这一步思维流三张卡共用整步起止、全显同一个「52.0s」。
  it('store 记账 → 卡面拿到思考窗（首片/末片/单片顺延）', () => {
    const st = useSessionStore.getState();
    st.applyEvent(deltaEv(1, 'reasoning_delta', 1, '想'));
    st.applyEvent(deltaEv(2, 'reasoning_delta', 2, '接着想'));
    st.applyEvent({
      id: 3, type: 'llm_usage', session_id: 's1', occurred_at: '2026-10-01T10:00:00Z',
      step_id: 7, payload: { iteration: 1, reasoning_tokens: 405 },
    } as unknown as WireEvent);
    st.applyEvent(fullEv(4, 'reasoning', '完整思考'));
    const s = useSessionStore.getState();
    const items = buildThoughtStream(s.events, s.steps, s.deltas, s.thinkSpans);
    expect(items).toHaveLength(1);
    expect(items[0].thinkStart).toBe('2026-10-01T10:00:00Z');
    expect(items[0].thinkEnd).toBe('2026-10-01T10:00:00Z'); // 多片 → 末片
    expect(items[0].reasoningTokens).toBe(405);
  });
});

describe('LiveOutputStream', () => {
  beforeEach(() => {
    useSessionStore.setState({
      selectedId: 's1',
      session: { session_id: 's1', status: 'running' } as never,
      events: [],
      deltas: {},
      steps: [],
    });
  });
  afterEach(() => cleanup());

  it('运行中：正文桶渲染「正在输出」实时流', () => {
    useSessionStore.setState({ deltas: { [deltaKey('text', 7, 1)]: { text: '正在写报告', lastSeq: 1, agent: 'a' } } });
    const { container } = render(<LiveOutputStream />);
    expect(container.querySelector('[data-testid="live-output"]')?.textContent).toContain('正在输出');
    expect(container.textContent).toContain('正在写报告');
  });

  it('无正文桶时思考桶渲染「正在思考」', () => {
    useSessionStore.setState({ deltas: { [deltaKey('reasoning', 7, 1)]: { text: '推理中', lastSeq: 1, agent: 'a' } } });
    const { container } = render(<LiveOutputStream />);
    expect(container.textContent).toContain('正在思考');
  });

  it('stepId 过滤：桶归属匹配才渲染（树形内嵌防跨环节重复）', () => {
    useSessionStore.setState({ deltas: { [deltaKey('text', 7, 1)]: { text: 'x', lastSeq: 1, agent: 'a' } } });
    const mine = render(<LiveOutputStream stepId={7} />);
    expect(mine.container.querySelector('[data-testid="live-output"]')).toBeTruthy();
    cleanup();
    const other = render(<LiveOutputStream stepId={8} />);
    expect(other.container.querySelector('[data-testid="live-output"]')).toBeNull();
    cleanup();
  });

  it('报告撰写态：正文累积为报告 JSON 时标签切「正在撰写报告」', () => {
    const shaped = '{"agent_name":"x","conclusion":"c","confidence":"high","summary":"s","domain":"d","symptom":"s';
    useSessionStore.setState({ deltas: { [deltaKey('text', 7, 1)]: { text: shaped, lastSeq: 1, agent: 'a' } } });
    const { container } = render(<LiveOutputStream />);
    expect(container.textContent).toContain('正在撰写报告');
    expect(container.textContent).not.toContain('正在输出');
  });

  it('终态不渲染', () => {
    useSessionStore.setState({
      session: { session_id: 's1', status: 'succeeded' } as never,
      deltas: { [deltaKey('text', 7, 1)]: { text: 'x', lastSeq: 1, agent: 'a' } },
    });
    const { container } = render(<LiveOutputStream />);
    expect(container.querySelector('[data-testid="live-output"]')).toBeNull();
  });

  it('空桶不渲染', () => {
    const { container } = render(<LiveOutputStream />);
    expect(container.querySelector('[data-testid="live-output"]')).toBeNull();
  });
});

// awaitingReply 60s 兜底解除（批次一百五十九）：SSE 断连时 session_created 走不到
// applyEvent，指示器曾永久卡死——兜底定时只兜死路，正常路径秒清不受影响。
describe('beginAwaitReply 兜底解除', () => {
  beforeEach(() => { vi.useFakeTimers(); });
  afterEach(() => { vi.useRealTimers(); });

  it('60s 后自动解除；期间 session_created 先到则提前清（幂等）', async () => {
    const { useSessionStore: useS } = await import('./sessionStore');
    useS.getState().beginAwaitReply();
    expect(useS.getState().awaitingReply).toBe(true);
    // 正常路径：session_created 到达即清（applyEvent 直清，非定时器）
    useS.setState({ awaitingReply: false });
    vi.advanceTimersByTime(60_000);
    expect(useS.getState().awaitingReply).toBe(false);

    // 死路兜底：置位后无事件到达，60s 定时解除
    useS.getState().beginAwaitReply();
    expect(useS.getState().awaitingReply).toBe(true);
    vi.advanceTimersByTime(59_999);
    expect(useS.getState().awaitingReply).toBe(true);
    vi.advanceTimersByTime(1);
    expect(useS.getState().awaitingReply).toBe(false);
  });
});
