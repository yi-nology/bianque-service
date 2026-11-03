// 终端会话层（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §6.2）。
//
// ⭐ 本层管**连接生命周期**：换票 → 建 WS → 收帧分发 → 断线退避重连 → 关闭。
// 它不碰 DOM、不碰 xterm（那些是渲染层的事）——分层与 octop 同款。
//
// ⭐ 断线重连要**重新换票**：票据一次性且 60s 过期，重连时拿旧票必被拒
// （「票据无效或已使用」）。所以重连流程是「换票 → 连」，不是「拿旧票连」。
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { issueTerminalTicket, terminalWsURL } from '../../../api/terminal';
import type { TerminalTarget } from '../../../api/terminal';
import { errMsg } from '../../../api/client';

export type TerminalStatus = 'idle' | 'connecting' | 'connected' | 'reconnecting' | 'closed' | 'error';

export interface TerminalSession {
  status: TerminalStatus;
  /** 错误文案（status=error 时）。 */
  error: string | null;
  /** 退出码（进程结束时）。 */
  exitCode: number | null;
}

export interface UseTerminalSession {
  session: TerminalSession;
  /** 启动连接（幂等：已在连接则忽略）。 */
  connect: (target?: TerminalTarget) => void;
  /** 主动断开（不再自动重连）。 */
  disconnect: () => void;
  /** 发送输入。 */
  sendInput: (data: string) => void;
  /** 发送尺寸。 */
  sendResize: (cols: number, rows: number) => void;
  /** 注册输出接收器（渲染层就绪后调用）。 */
  setSink: (sink: ((text: string) => void) | null) => void;
}

const BASE_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 15_000;

export function useTerminalSession(sessionID: string): UseTerminalSession {
  const [status, setStatus] = useState<TerminalStatus>('idle');
  const [error, setError] = useState<string | null>(null);
  const [exitCode, setExitCode] = useState<number | null>(null);

  const wsRef = useRef<WebSocket | null>(null);
  const sinkRef = useRef<((text: string) => void) | null>(null);
  const retryRef = useRef(0);
  const timerRef = useRef<number | null>(null);
  const manualCloseRef = useRef(false);
  const aliveRef = useRef(true);
  // 会话 id 走 ref：换会话时重连要用新的（票据按会话解析目标主机）。
  const sessionIDRef = useRef(sessionID);
  sessionIDRef.current = sessionID;
  // connect 自身在 onclose 里被调用（自引用）⇒ 走 ref，避免依赖数组自引用
  // （eslint exhaustive-deps 会要求把 connect 放进 deps ⇒ useCallback 依赖自变 ⇒ 重建）。
  const connectRef = useRef<(t?: TerminalTarget) => void>(() => {});

  const setSink = useCallback((sink: ((text: string) => void) | null) => {
    sinkRef.current = sink;
  }, []);

  const send = useCallback((payload: unknown) => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    ws.send(JSON.stringify(payload));
  }, []);

  const sendInput = useCallback(
    (data: string) => send({ type: 'input', data }),
    [send],
  );

  const sendResize = useCallback(
    (cols: number, rows: number) => send({ type: 'resize', cols, rows }),
    [send],
  );

  const connect = useCallback((target: TerminalTarget = 'local') => {
    if (!aliveRef.current) return;
    if (wsRef.current && wsRef.current.readyState <= WebSocket.OPEN) return;
    manualCloseRef.current = false;
    setStatus(retryRef.current > 0 ? 'reconnecting' : 'connecting');
    setError(null);

    void issueTerminalTicket(sessionIDRef.current, target)
      .then((tk) => {
        if (!aliveRef.current) return;
        // ws_path 用服务端返回的（路径单源在后端，见 api/terminal.ts 注释）。
        const ws = new WebSocket(terminalWsURL(tk.ticket, tk.ws_path));
        wsRef.current = ws;

        ws.onopen = () => {
          if (!aliveRef.current) {
            ws.close();
            return;
          }
          retryRef.current = 0;
          setStatus('connected');
        };
        ws.onmessage = (ev) => {
          if (typeof ev.data !== 'string') return;
          let frame: { type?: string; data?: string; code?: number; msg?: string };
          try {
            frame = JSON.parse(ev.data) as typeof frame;
          } catch {
            return;
          }
          switch (frame.type) {
            case 'output':
              if (frame.data) sinkRef.current?.(frame.data);
              break;
            case 'exit':
              setExitCode(typeof frame.code === 'number' ? frame.code : null);
              setStatus('closed');
              ws.close();
              break;
            case 'error':
              setError(frame.msg ?? '终端错误');
              setStatus('error');
              break;
            default:
              break;
          }
        };
        ws.onerror = () => {
          // onclose 紧随其后，重连逻辑统一在 onclose。
        };
        ws.onclose = () => {
          wsRef.current = null;
          if (!aliveRef.current || manualCloseRef.current) {
            setStatus('closed');
            return;
          }
          // 退避重连：1s → 2s → 4s … 封顶 15s；每次重连**重新换票**。
          const delay = Math.min(BASE_BACKOFF_MS * 2 ** retryRef.current, MAX_BACKOFF_MS);
          retryRef.current += 1;
          setStatus('reconnecting');
          timerRef.current = window.setTimeout(() => {
            if (aliveRef.current) connectRef.current();
          }, delay);
        };
      })
      .catch((e) => {
        if (!aliveRef.current) return;
        setError(errMsg(e, '终端连接失败'));
        setStatus('error');
      });
  }, []);

  // 自引用落到 ref（见 connectRef 注释）。
  connectRef.current = connect;

  const disconnect = useCallback(() => {
    manualCloseRef.current = true;
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    send({ type: 'close' });
    wsRef.current?.close();
    wsRef.current = null;
    setStatus('closed');
  }, [send]);

  useEffect(() => {
    aliveRef.current = true;
    return () => {
      aliveRef.current = false;
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
      wsRef.current?.close();
      wsRef.current = null;
    };
  }, []);

  // ⚠️ 返回值**必须稳定引用**（批次四百七十一）：此前直接返回**新对象字面量**
  // ⇒ 每次渲染都是新引用 ⇒ 消费方写 `useEffect(..., [term])` 时**每次渲染都跑 cleanup**
  //   （TerminalTab 的「卸载时清 sink」effect）⇒ **sink 被反复清空** ⇒
  //   WS 收到的 output 帧在写进 xterm 前就被丢弃。
  //   实弹症状：终端状态「已连接」、按钮变「断开」，但**屏幕上���个字符都没有**
  //   （探针实证：output 帧到达时 hasSink=false）。
  // ⇒ 这里用 useMemo 把引用钉住（session 变化时更新，其余字段是稳定回调）。
  const session = useMemo(
    () => ({ status, error, exitCode }),
    [status, error, exitCode],
  );
  return useMemo(
    () => ({ session, connect, disconnect, sendInput, sendResize, setSink }),
    [session, connect, disconnect, sendInput, sendResize, setSink],
  );
}
