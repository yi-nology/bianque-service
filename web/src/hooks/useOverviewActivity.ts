// 总览实时活动流订阅（批次一百五十八）：GET /api/v1/overview/activity SSE 尾随。
// 复用 useSessionEvents 的连接纪律：fetch 流式（Bearer 头 EventSource 带不了）+
// after 游标续传 + 1s→8s 指数退避重连 + 401 终止走全局鉴权框。列表只保留最近
// max 条（新→旧），事件帧统一 activity 类型、载荷携带行数据。
import { useEffect, useRef, useState } from 'react';
import { clientId, notifyUnauthorized, token } from '../api/client';

export interface ActivityItem {
  id: number;
  session_id: string;
  type: string; // repo.ActivityTypes：session_created/session_finished/alert_received/…
  level: string;
  title: string;
  creator: string;
  created_at: string;
}

const BASE_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 8000;

export function useOverviewActivity(enabled: boolean, max = 30): { items: ActivityItem[]; connected: boolean } {
  const [items, setItems] = useState<ActivityItem[]>([]);
  const [connected, setConnected] = useState(false);
  const cursor = useRef(0);

  useEffect(() => {
    if (!enabled) return;
    let disposed = false;
    let attempts = 0;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const controller = new AbortController();

    const onFrame = (data: string) => {
      try {
        const row = JSON.parse(data) as ActivityItem;
        row.id = Number(row.id ?? 0);
        if (!Number.isFinite(row.id) || row.id <= 0) return; // 防御：坏游标帧丢弃
        cursor.current = Math.max(cursor.current, row.id);
        setItems((prev) => [row, ...prev].slice(0, max)); // 新→旧，封顶
      } catch {
        /* 心跳等不可解析帧忽略 */
      }
    };

    const scheduleReconnect = () => {
      setConnected(false);
      if (disposed) return;
      const delay = Math.min(BASE_BACKOFF_MS * 2 ** attempts, MAX_BACKOFF_MS);
      attempts += 1;
      timer = setTimeout(connect, delay);
    };

    const connect = async (): Promise<void> => {
      if (disposed) return;
      try {
        const resp = await fetch(`/api/v1/overview/activity?after=${cursor.current}`, {
          headers: { Authorization: `Bearer ${token()}`, 'X-Client-ID': clientId(), Accept: 'text/event-stream' },
          signal: controller.signal,
        });
        if (!resp.ok || !resp.body) {
          if (resp.status === 401) {
            notifyUnauthorized();
            return;
          }
          throw new Error(`活动流 HTTP ${resp.status}`);
        }
        attempts = 0;
        setConnected(true);
        const reader = resp.body.getReader();
        const decoder = new TextDecoder();
        let buf = '';
        for (;;) {
          const { done, value } = await reader.read();
          if (disposed) return;
          if (done) throw new Error('stream closed');
          buf += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n');
          let idx: number;
          while ((idx = buf.indexOf('\n\n')) !== -1) {
            const frame = buf.slice(0, idx);
            buf = buf.slice(idx + 2);
            const data: string[] = [];
            for (const line of frame.split('\n')) {
              if (line.startsWith(':')) continue; // SSE 注释/心跳
              if (line.startsWith('data:')) data.push(line.slice(5).replace(/^ /, ''));
            }
            if (data.length > 0) onFrame(data.join('\n'));
          }
        }
      } catch (err) {
        if (disposed || (err instanceof DOMException && err.name === 'AbortError')) return;
        scheduleReconnect();
      }
    };

    void connect();
    return () => {
      disposed = true;
      controller.abort();
      if (timer) clearTimeout(timer);
      setConnected(false);
    };
  }, [enabled, max]);

  return { items, connected };
}
