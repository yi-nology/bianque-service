// 会话事件流 hook：EventSource 订阅 bianque SSE（历史回放 + 实时增量，after 游标续传）。
import { useEffect, useRef, useState } from 'react';

export interface WireEvent {
  id: number;
  type: string;
  level: string;
  session_id: string;
  case_id?: string;
  payload?: Record<string, unknown>;
  occurred_at: string;
}

export function useSessionEvents(sessionID: string | null): { events: WireEvent[]; connected: boolean } {
  const [events, setEvents] = useState<WireEvent[]>([]);
  const [connected, setConnected] = useState(false);
  const cursor = useRef(0);

  useEffect(() => {
    if (!sessionID) {
      setEvents([]);
      return;
    }
    setEvents([]);
    cursor.current = 0;

    const es = new EventSource(`/api/v1/sessions/${sessionID}/events`);
    es.onopen = () => setConnected(true);
    es.onerror = () => setConnected(false);
    es.onmessage = (m) => {
      try {
        const e = JSON.parse(m.data) as WireEvent;
        e.id = Number(e.id ?? 0);
        cursor.current = Math.max(cursor.current, e.id);
        setEvents((prev) => (prev.some((x) => x.id === e.id) ? prev : [...prev, e]));
      } catch {
        /* 忽略无法解析的心跳帧 */
      }
    };
    return () => es.close();
  }, [sessionID]);

  return { events, connected };
}
