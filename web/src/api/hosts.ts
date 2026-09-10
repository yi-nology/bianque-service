// 目标机预检端点：创建会话前探测 SSH 可达性（ask-ops MCP 转发）。
import { BASE, get } from './client';

export interface HostProbeView {
  available: boolean; // 探测服务可用（false 时 reachable 无意义）
  local: boolean; // host 指向服务本机（采集走本地 subprocess）
  reachable: boolean; // SSH 可达
  reason: string;
  latency_ms: number;
}

export function probeHost(host: string): Promise<HostProbeView> {
  const q = encodeURIComponent(host);
  return get<HostProbeView>(`${BASE}/hosts/probe?host=${q}`);
}
