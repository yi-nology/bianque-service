// SSE 订阅：?after= 游标续传 + 断线指数退避手动重连（1s→8s 封顶）。
// 用 fetch 流式读取而非 EventSource：鉴权模式（D-2）要求 Bearer 头，EventSource 无法
// 设置请求头（曾致 auth 部署下事件流永远 401）；fetch 可带头，服务端安全面不变。
// 帧格式标准 SSE：空行分帧，帧内 event:/data:/id: 行；服务端 keepalive 无 data，忽略。
import { useEffect, useRef } from 'react';
import { clientId, notifyUnauthorized, token } from '../api/client';
import { useSessionStore } from '../store/sessionStore';
import type { WireEvent } from '../types/domain';

const BASE_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 8000;

// 解析一个 SSE 帧（不含结尾空行）→ {type, data}；无 data 的帧（keepalive/注释）返回 null。
export function parseSSEFrame(raw: string): { type: string; data: string } | null {
  let type = 'message';
  const data: string[] = [];
  for (const line of raw.split('\n')) {
    if (line.startsWith(':')) continue; // SSE 注释/心跳
    if (line.startsWith('event:')) type = line.slice(6).trim();
    else if (line.startsWith('data:')) data.push(line.slice(5).replace(/^ /, ''));
    // id:/retry: 不需要——游标取 JSON payload 的 id（与旧 EventSource 路径一致）
  }
  if (data.length === 0) return null;
  return { type, data: data.join('\n') };
}

export function useSessionEvents(sessionID: string | null): void {
  const applyEvent = useSessionStore((s) => s.applyEvent);
  const setConnected = useSessionStore((s) => s.setConnected);
  const cursor = useRef(0);

  useEffect(() => {
    setConnected(false);
    if (!sessionID) return;
    cursor.current = 0;

    let disposed = false;
    let attempts = 0;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const controller = new AbortController();

    const onFrame = (type: string, data: string) => {
      try {
        const e = JSON.parse(data) as WireEvent;
        e.type = type; // 帧 event: 字段即事件类型（与 JSON 内 type 同源，以帧头为准）
        e.id = Number(e.id ?? 0);
        // 防御：Number 解析出 NaN/Infinity 会永久污染游标（后续 after=NaN 全部失败），丢弃该帧
        if (!Number.isFinite(e.id)) return;
        cursor.current = Math.max(cursor.current, e.id);
        applyEvent(e);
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

    // 回填（批次一百八十）：REST 拉存量事件后再开 SSE——时间线渲染不再依赖 SSE
    // 连接健康（容器重启/断线窗口不丢对话上下文）。回填失败不阻塞：cursor 保持 0，
    // SSE after=0 全量重放兜底；回填成功则 cursor 推进，SSE 只发实时增量。
    const backfill = async (): Promise<void> => {
      try {
        const resp = await fetch(`/api/v1/sessions/${sessionID}/events?format=json&limit=500`, {
          headers: { Authorization: `Bearer ${token()}`, 'X-Client-ID': clientId() },
        });
        if (!resp.ok) return;
        const body = (await resp.json()) as { data?: WireEvent[] };
        for (const e of body.data ?? []) {
          e.id = Number(e.id ?? 0);
          if (!Number.isFinite(e.id)) continue;
          cursor.current = Math.max(cursor.current, e.id);
          applyEvent(e);
        }
      } catch {
        /* 回填失败：SSE after=0 全量重放兜底 */
      }
    };

    const connect = async (): Promise<void> => {
      if (disposed) return;
      try {
        const resp = await fetch(`/api/v1/sessions/${sessionID}/events?after=${cursor.current}`, {
          headers: { Authorization: `Bearer ${token()}`, 'X-Client-ID': clientId(), Accept: 'text/event-stream' },
          signal: controller.signal,
        });
        if (!resp.ok || !resp.body) {
          // 401：JWT 失效——走全局鉴权框并终止重连（重连只会继续 401，事件流此前会
          // 静默断流数小时而鉴权框永不弹出）。404：会话已删除/越权——详情层已有
          // detailError 错误态可见，事件流停止轮询死会话。两者都不再退避重试。
          if (resp.status === 401) {
            notifyUnauthorized();
            return;
          }
          if (resp.status === 404) {
            console.warn(`[sse] 会话 ${sessionID} 不存在，停止事件流重连`);
            return;
          }
          throw new Error(`SSE HTTP ${resp.status}`);
        }
        attempts = 0;
        setConnected(true);

        const reader = resp.body.getReader();
        const decoder = new TextDecoder();
        let buf = '';
        for (;;) {
          const { done, value } = await reader.read();
          if (disposed) return;
          if (done) throw new Error('stream closed'); // 服务端关闭：走重连
          buf += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n');
          let idx: number;
          while ((idx = buf.indexOf('\n\n')) !== -1) {
            const frame = parseSSEFrame(buf.slice(0, idx));
            buf = buf.slice(idx + 2);
            if (frame) onFrame(frame.type, frame.data);
          }
        }
      } catch (err) {
        if (disposed || (err instanceof DOMException && err.name === 'AbortError')) return;
        scheduleReconnect();
      }
    };

    void backfill().then(connect);

    return () => {
      disposed = true;
      controller.abort();
      if (timer) clearTimeout(timer);
      setConnected(false);
    };
  }, [sessionID, applyEvent, setConnected]);
}
