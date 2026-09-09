// 会话列表轮询（多操作者场景：别人的新建/状态变化要能看见），返回手动刷新。
import { useEffect } from 'react';
import { useSessionStore } from '../store/sessionStore';

export function useSessionPolling(intervalMs = 10_000): { refresh: () => void } {
  const refreshSessions = useSessionStore((s) => s.refreshSessions);

  useEffect(() => {
    refreshSessions();
    const t = setInterval(refreshSessions, intervalMs);
    return () => clearInterval(t);
  }, [refreshSessions, intervalMs]);

  return { refresh: refreshSessions };
}
