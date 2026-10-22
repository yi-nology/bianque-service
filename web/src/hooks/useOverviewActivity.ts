// 总览实时活动流订阅（批次一百五十八）：GET /api/v1/overview/activity SSE 尾随。
// 复用 useSessionEvents 的连接纪律：fetch 流式（Bearer 头 EventSource 带不了）+
// after 游标续传 + 1s→8s 指数退避重连 + 401 终止走全局鉴权框。列表只保留最近
// max 条（新→旧），事件帧统一 activity 类型、载荷携带行数据。
//
// # 帧类型不再手写
//
// 帧形态此前在本文件里**手写**了一份（ActivityItem），与生产者
// （internal/repo.ActivityRow）无任何校验关系——生产者改字段，前端这份
// 不跟着改，活动流静默少字段。现改为从 IDL 生成的类型
// （idl/overview.thrift 的 ActivityItemView，make ts-gen 产出）；
// 字段集与生产者的对齐由 biz/handler/bianque/activity_wire_test.go 钉住。
//
// # 消费侧仍需运行时校验（批次三百五十八补强）
//
// 契约测试钉住的是「**生产侧**吐出的字节 == IDL 声明」——它管的是后端。
// 但本文件是**消费侧**：`JSON.parse(data) as ActivityItemView` 是**类型断言**，
// 它是**编译期**的，对 SSE 帧这种外部输入零运行时保护——后端换了字段名、
// 或网关/反代改了响应体，前端仍照常编译、照常渲染，只是内容静默变空
// （多余字段被丢弃、缺失字段变 undefined）。页面不会报错，只会「显示不对」。
//
// 故补 isActivityItem 形状守卫：坏帧**丢弃**而不是半截接受。
// 守卫的字段集与 IDL 的 ActivityItemView 逐字对齐（改了 IDL 即改守卫，
// 两处由 activity_wire_test.go 的生产侧比对间接互锁）。
import { useEffect, useRef, useState } from 'react';
import { clientId, notifyUnauthorized, token } from '../api/client';
import type { ActivityItemView } from '../types/api/overview';

// isActivityItem 活动帧形状守卫：键在不在 + 值类型对不对。
//
// 判据只查形状，不查业务取值（level 是否合法、type 是否属
// repo.ActivityTypes 族等由后端负责——前端不该复制那份清单）。
export function isActivityItem(v: unknown): v is ActivityItemView {
  if (typeof v !== 'object' || v === null || Array.isArray(v)) return false;
  const r = v as Record<string, unknown>;
  return (
    typeof r.id === 'number' &&
    typeof r.session_id === 'string' &&
    typeof r.type === 'string' &&
    typeof r.level === 'string' &&
    typeof r.title === 'string' &&
    typeof r.creator === 'string' &&
    typeof r.created_at === 'string'
  );
}

const BASE_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 8000;

export function useOverviewActivity(enabled: boolean, max = 30): { items: ActivityItemView[]; connected: boolean } {
  const [items, setItems] = useState<ActivityItemView[]>([]);
  const [connected, setConnected] = useState(false);
  const cursor = useRef(0);

  useEffect(() => {
    if (!enabled) return;
    let disposed = false;
    let attempts = 0;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const controller = new AbortController();

    const onFrame = (data: string) => {
      let parsed: unknown;
      try {
        parsed = JSON.parse(data);
      } catch {
        return; // 心跳等不可解析帧忽略
      }
      // 形状守卫（批次三百五十八补强）：漂移帧丢弃，而非以断言半截接受。
      if (!isActivityItem(parsed)) return;
      const row = parsed;
      row.id = Number(row.id ?? 0);
      if (!Number.isFinite(row.id) || row.id <= 0) return; // 防御：坏游标帧丢弃
      cursor.current = Math.max(cursor.current, row.id);
      setItems((prev) => [row, ...prev].slice(0, max)); // 新→旧，封顶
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
