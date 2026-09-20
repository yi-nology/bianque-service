// 会话列表轮询（多操作者场景：别人的新建/状态变化要能看见），返回手动刷新。
// whenHidden 刻意缺省 true：后台标签页也持续拉取，切回即见最新（与审批/总览的
// 隐藏跳过语义不同，勿「统一」）。
import { useSessionStore } from '../store/sessionStore';
import { usePolling } from './usePolling';

export function useSessionPolling(intervalMs = 10_000): { refresh: () => void } {
  const refreshSessions = useSessionStore((s) => s.refreshSessions);
  usePolling(refreshSessions, intervalMs);
  return { refresh: refreshSessions };
}
