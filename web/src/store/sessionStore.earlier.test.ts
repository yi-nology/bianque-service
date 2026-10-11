// 「加载更早」补页（批二百九十三追一）单测：游标=最小非锚点事件（锚点豁免使窗头
// 恒有会话起点锚点，拿它当游标永远空页）、补页合并去重升序、eventsDropped 回收递减、
// 短页判尽/满页零新增不判尽、补回帧裁剪豁免（live 新帧不再裁掉用户补的历史）、
// 切会话复位与回包迟到不串台。
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useSessionStore } from './sessionStore';
import { listEventsBefore } from '../api/sessions';
import type { WireEvent } from '../types/domain';

vi.mock('../api/sessions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/sessions')>();
  return { ...actual, listEventsBefore: vi.fn() };
});

function ev(id: number, type = 'tool_result'): WireEvent {
  return { id, type, session_id: 's1', occurred_at: '2026-10-01T10:00:00Z', payload: {} } as unknown as WireEvent;
}

const mockedBefore = vi.mocked(listEventsBefore);

describe('sessionStore 加载更早补页', () => {
  beforeEach(() => {
    useSessionStore.getState().clearSelected(); // 兼清 earlierLoadedIds 豁免集（模块级）
    useSessionStore.setState({ selectedId: 's1', earlierLoading: false, earlierExhausted: false });
    mockedBefore.mockReset();
  });

  it('补页合并去重升序 + eventsDropped 回收递减；短页判尽', async () => {
    useSessionStore.setState({ events: [ev(10, 'user_input'), ev(100)], eventsDropped: 50 });
    mockedBefore.mockResolvedValue([ev(10, 'user_input'), ev(50), ev(60)]); // id 10 已在场去重
    await useSessionStore.getState().loadEarlier();
    const s = useSessionStore.getState();
    expect(mockedBefore).toHaveBeenCalledWith('s1', 100, 500); // 游标=最小非锚点 100（不是窗头锚点 10）
    expect(s.events.map((e) => e.id)).toEqual([10, 50, 60, 100]);
    expect(s.eventsDropped).toBe(48); // 回收 2 帧（地板 0 之上照减）
    expect(s.earlierExhausted).toBe(true); // 3 条短页=已到会话起点
  });

  it('满页零新增（回放进行中重叠页）不判尽', async () => {
    // 窗内已含 1..500 全部帧；补页回 500 条全是重叠 → 零回收、不判尽
    useSessionStore.setState({
      events: Array.from({ length: 500 }, (_, i) => ev(i + 1)),
      eventsDropped: 5,
    });
    mockedBefore.mockResolvedValue(Array.from({ length: 500 }, (_, i) => ev(i + 1)));
    await useSessionStore.getState().loadEarlier();
    const s = useSessionStore.getState();
    expect(s.events).toHaveLength(500);
    expect(s.eventsDropped).toBe(5); // 零回收不动
    expect(s.earlierExhausted).toBe(false); // 满页不判尽：游标推进后可再试
  });

  it('窗内全锚点=无缺段，不发请求直接判尽', async () => {
    useSessionStore.setState({ events: [ev(1, 'session_created'), ev(2, 'user_input')], eventsDropped: 0 });
    await useSessionStore.getState().loadEarlier();
    expect(mockedBefore).not.toHaveBeenCalled();
    expect(useSessionStore.getState().earlierExhausted).toBe(true);
  });

  it('补回帧裁剪豁免：live 新帧触发头部裁剪时保留用户补的历史', async () => {
    // 窗内 1000 帧（id 500..1499）已到 MAX_EVENTS；补回 100/200 后新帧 1500 触发裁剪
    useSessionStore.setState({
      events: Array.from({ length: 1000 }, (_, i) => ev(i + 500)),
      eventsDropped: 499,
    });
    mockedBefore.mockResolvedValue([ev(100), ev(200)]);
    await useSessionStore.getState().loadEarlier();
    expect(useSessionStore.getState().events).toHaveLength(1002);
    useSessionStore.getState().applyEvent(ev(1500));
    const s = useSessionStore.getState();
    const ids = s.events.map((e) => e.id);
    expect(ids).toContain(100); // 补回帧豁免
    expect(ids).toContain(200);
    expect(ids).not.toContain(500); // 未保护的窗头被裁（溢出段只留豁免+锚点）
    expect(s.eventsDropped).toBe(498); // 记账：补页回收 -2（497）+ 新帧裁 1（+1）=498
  });

  it('切会话复位：loading/exhausted 清零，回包迟到不串台', async () => {
    useSessionStore.setState({ events: [ev(100)], eventsDropped: 3 });
    let release: (v: WireEvent[]) => void = () => {};
    mockedBefore.mockReturnValue(new Promise((res) => (release = res)));
    const p = useSessionStore.getState().loadEarlier();
    useSessionStore.getState().selectSession('s2');
    release([ev(50)]);
    await p;
    const s = useSessionStore.getState();
    expect(s.events).toHaveLength(0); // s2 复位后未被 s1 回包污染
    expect(s.earlierLoading).toBe(false);
    expect(s.earlierExhausted).toBe(false);
    expect(s.eventsDropped).toBe(0);
  });
});
