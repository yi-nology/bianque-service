// SSE 订阅：?after= 游标续传 + 断线指数退避手动重连（1s→8s 封顶）。
// 不依赖 EventSource 原生重连——原生重连不带 after，断线期间的事件会丢。
// 帧带命名 event 字段（如 `event: step_started`），onmessage 不触发，
// 必须按 EVENT_TYPES 逐类型 addEventListener。
import { useEffect, useRef } from 'react';
import { useSessionStore } from '../store/sessionStore';
import { EVENT_TYPES } from '../types/domain';
import type { WireEvent } from '../types/domain';

const BASE_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 8000;

export function useSessionEvents(sessionID: string | null): void {
  const applyEvent = useSessionStore((s) => s.applyEvent);
  const setConnected = useSessionStore((s) => s.setConnected);
  const cursor = useRef(0);

  useEffect(() => {
    setConnected(false);
    if (!sessionID) return;
    cursor.current = 0;

    let es: EventSource | null = null;
    let disposed = false;
    let attempts = 0;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const onFrame = (m: MessageEvent) => {
      try {
        const e = JSON.parse(m.data) as WireEvent;
        e.id = Number(e.id ?? 0);
        // 防御：Number 解析出 NaN/Infinity 会永久污染游标（后续 after=NaN 全部失败），丢弃该帧
        if (!Number.isFinite(e.id)) return;
        cursor.current = Math.max(cursor.current, e.id);
        applyEvent(e);
      } catch {
        /* 心跳等不可解析帧忽略 */
      }
    };

    const connect = () => {
      if (disposed) return;
      es = new EventSource(`/api/v1/sessions/${sessionID}/events?after=${cursor.current}`);
      es.onopen = () => {
        attempts = 0;
        setConnected(true);
      };
      for (const t of EVENT_TYPES) es.addEventListener(t, onFrame as EventListener);
      es.onerror = () => {
        setConnected(false);
        es?.close();
        if (disposed) return;
        const delay = Math.min(BASE_BACKOFF_MS * 2 ** attempts, MAX_BACKOFF_MS);
        attempts += 1;
        timer = setTimeout(connect, delay);
      };
    };
    connect();

    return () => {
      disposed = true;
      if (timer) clearTimeout(timer);
      es?.close();
      setConnected(false);
    };
  }, [sessionID, applyEvent, setConnected]);
}
