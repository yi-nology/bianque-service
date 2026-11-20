// SSE 订阅：?after= 游标续传 + 断线指数退避手动重连（1s→8s 封顶）。
// 用 fetch 流式读取而非 EventSource：鉴权模式（D-2）要求 Bearer 头，EventSource 无法
// 设置请求头（曾致 auth 部署下事件流永远 401）；fetch 可带头，服务端安全面不变。
// 帧格式标准 SSE：空行分帧，帧内 event:/data:/id: 行；服务端 keepalive 无 data，忽略。
import { useEffect, useRef } from 'react';
import { clientId, notifyUnauthorized, token, TOKEN_CHANGED_EVENT } from '../api/client';
import { getSessionSnapshot, listEventsBefore } from '../api/sessions';
import { useSessionStore } from '../store/sessionStore';
import { normalizeWireEvent } from '../utils/wireEvent';
import type { WireEvent } from '../types/domain';

const BASE_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 8000;

// 回填翻页参数：单页 500（服务端 JSON 模式上限 2000，保守取同 SSE 回放一致的页宽），
// 硬上限 10 页=5000 条——长会话（LLM delta 逐条落库）事件动辄数千，单页只够头部，
// 中段审批/报告事件在窗口外永不可见（一百八十三实弹：40 次调用会话审批事件 ~#2900，
// 待审批时间线无审批卡）。
export const EVENT_PAGE_SIZE = 500;
export const EVENT_PAGE_CAP = 10;

// 分页回填存量事件：按 after 游标翻页至短页（或上限），返回推进后的游标（=已拉到的
// 最大事件 id）。单页失败即止：已拉到的部分生效，SSE 从该游标续传兜底。
//
// maxPages：首屏只补一页（P2 起快照已给齐首屏事实，历史事件由「加载更早」按需补）；
// 「加载更早」复用缺省上限。首屏翻 10 页 × 500 = 5000 条曾是首屏最大的 REST 开销。
export async function backfillEvents(
  sessionID: string,
  apply: (e: WireEvent) => void,
  startAfter = 0,
  maxPages = EVENT_PAGE_CAP,
): Promise<number> {
  let cursor = startAfter;
  for (let page = 0; page < maxPages; page++) {
    const resp = await fetch(
      `/api/v1/sessions/${sessionID}/events?format=json&after=${cursor}&limit=${EVENT_PAGE_SIZE}`,
      { headers: { Authorization: `Bearer ${token()}`, 'X-Client-ID': clientId() } },
    );
    if (!resp.ok) return cursor;
    const body = (await resp.json()) as { data?: WireEvent[] };
    const evs = body.data ?? [];
    for (const e of evs) {
      e.id = Number(e.id ?? 0);
      if (!Number.isFinite(e.id)) continue; // NaN/Infinity 会污染游标，丢弃该帧
      cursor = Math.max(cursor, e.id);
      apply(normalizeWireEvent(e));
    }
    if (evs.length < EVENT_PAGE_SIZE) break; // 短页=已到尾
  }
  return cursor;
}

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
  const setReconnectCount = useSessionStore((s) => s.setReconnectCount);
  // 手动重连触发器（批三百）：tick 变化重跑本效应=断线处原地重连；游标跨重连续传
  //（只有换会话才清零），不整窗重放。
  const reconnectTick = useSessionStore((s) => s.reconnectTick);
  const hydrateSnapshot = useSessionStore((s) => s.hydrateSnapshot);
  const cursor = useRef(0);
  const lastSid = useRef<string | null>(null);

  useEffect(() => {
    setConnected(false);
    if (!sessionID) return;
    if (lastSid.current !== sessionID) {
      cursor.current = 0;
      lastSid.current = sessionID;
    }

    let disposed = false;
    let attempts = 0;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const controller = new AbortController();
    const pendingListeners: Array<() => void> = [];

    // waitForTokenChange 401 后挂起等待重新登录（批次二百追加一）：此前 401 直接终止
    // 重连且 effect 不观察 token——JWT 过期→登录框重新登录后事件流死到手动刷新，
    // 多轮时间线只剩 REST 步骨架（无用户气泡/意图卡，退化裸骨架态，实弹截图在案）。
    // 登录成功经 setToken 派发 TOKEN_CHANGED_EVENT，此处监听后游标清零全量重放
    //（身份已切换，旧游标无意义；服务端按新身份 sessGuard 鉴权）。
    const waitForTokenChange = (onReady: () => void): void => {
      const onChange = (): void => {
        window.removeEventListener(TOKEN_CHANGED_EVENT, onChange);
        const i = pendingListeners.indexOf(onChange);
        if (i >= 0) pendingListeners.splice(i, 1);
        if (disposed) return;
        // 身份已切换：游标清零后重新走一遍「快照 + 尾部订阅」，而不是 after=0 全量
        // 回放（P2 前这里是 10 页 × 500 条的重放）。
        cursor.current = 0;
        attempts = 0;
        onReady();
      };
      pendingListeners.push(onChange);
      window.addEventListener(TOKEN_CHANGED_EVENT, onChange);
    };

    const onFrame = (type: string, data: string) => {
      try {
        const e = JSON.parse(data) as WireEvent;
        e.type = type; // 帧 event: 字段即事件类型（与 JSON 内 type 同源，以帧头为准）
        e.id = Number(e.id ?? 0);
        // 防御：Number 解析出 NaN/Infinity 会永久污染游标（后续 after=NaN 全部失败），丢弃该帧
        if (!Number.isFinite(e.id)) return;
        cursor.current = Math.max(cursor.current, e.id);
        // normalizeWireEvent 兜底：服务端旧版本/代理改写致帧缺 occurred_at 时从 created_at 归一
        applyEvent(normalizeWireEvent(e));
      } catch {
        /* 心跳等不可解析帧忽略 */
      }
    };

    const scheduleReconnect = () => {
      setConnected(false);
      if (disposed) return;
      const delay = Math.min(BASE_BACKOFF_MS * 2 ** attempts, MAX_BACKOFF_MS);
      attempts += 1;
      setReconnectCount(attempts); // 重试计数透出（ConnectionChip「已重试 N 次」）
      timer = setTimeout(connect, delay);
    };

    // 首屏取数（P2）：**先快照、后订阅**。
    //
    // ① 快照一次给齐 session/steps/approvals/事件游标（首屏请求数 3~4 → 1）；
    // ② 不需要「先订阅再查快照」：服务端 SSE 是**回放式**的（repo.ListEvents(after=)
    //    把 after 之后的全量按序补发），所以「快照拿 last_event_id → 订阅
    //    after=last_event_id」协议上不会丢快照之后产生的事件（其 id 必 > 游标）；
    //    先订阅反而要写去重合并，多一条易错的路径；
    // ③ 快照失败退化成旧行为（单页回填 + SSE after=cursor），不白屏。
    const bootstrap = async (): Promise<void> => {
      try {
        const snap = await getSessionSnapshot(sessionID);
        if (disposed) return;
        hydrateSnapshot(snap);
        cursor.current = Number.isFinite(snap.last_event_id) ? snap.last_event_id : 0;
        // 首屏历史补齐（批次623）：快照只给 session/steps/approvals/游标——user_input、
        // 意图路由、通知、审批等**事件面**不在快照里，刷新后对话看起来像「报告查看器」。
        // ⇒ 取游标之前最近一页（before=游标+1，≤500 条）经 applyEvent 合并（幂等去重、
        // 锚点裁剪豁免），游标保持 last_event_id，SSE 仍从游标续传不重放。
        // 更早的历史由「加载更早」按需补；这里只补一页，避免回到 P2 前的多页首屏。
        if (cursor.current > 0) {
          try {
            const rows = await listEventsBefore(sessionID, cursor.current + 1, EVENT_PAGE_SIZE);
            if (disposed) return;
            for (const e of rows ?? []) applyEvent(e);
          } catch {
            /* 历史补页失败不阻断 SSE 续传（时间线退回 steps/报告兜底） */
          }
        }
      } catch {
        /* 快照失败：下面按游标补一页兜底 */
      }
    };

    // 游标 0 = 该会话尚无事件（或快照失败）：补**一页**即可（≤500 条），不再翻 10 页。
    // 更早的历史由「加载更早」按需补，首屏不做 5000 条回填。
    const boot = async (): Promise<void> => {
      await bootstrap();
      if (cursor.current !== 0) return;
      try {
        cursor.current = await backfillEvents(
          sessionID,
          (e) => {
            cursor.current = Math.max(cursor.current, e.id);
            applyEvent(e);
          },
          0,
          1,
        );
      } catch {
        /* 回填失败：SSE after=cursor（或 0）重放兜底 */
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
          // 401：JWT 失效——走全局鉴权框并挂起等待重新登录（TOKEN_CHANGED_EVENT 触发
          // 游标清零全量回放+重连；重试只会继续 401）。404：会话已删除/越权——详情层
          // 已有 detailError 错误态可见，事件流停止轮询死会话。两者都不再退避重试。
          if (resp.status === 401) {
            notifyUnauthorized();
            waitForTokenChange(() => void boot().then(connect));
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
        setReconnectCount(0);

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

    void boot().then(connect);

    return () => {
      disposed = true;
      controller.abort();
      if (timer) clearTimeout(timer);
      for (const off of pendingListeners.splice(0)) {
        window.removeEventListener(TOKEN_CHANGED_EVENT, off);
      }
      setConnected(false);
    };
  }, [sessionID, reconnectTick, applyEvent, setConnected, setReconnectCount, hydrateSnapshot]);
}
