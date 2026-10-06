// 目标机预检端点：创建会话前探测 SSH 可达性（ask-ops MCP 转发）。
// 类型单源：IDL 生成件（types/api，HostProbeView 在 sessions 域，idl/session.thrift）。
import type { HostProbeView } from '../types/api';
import { BASE, get } from './client';

export type { HostProbeReq, HostProbeView } from '../types/api';

export function probeHost(host: string): Promise<HostProbeView> {
  const q = encodeURIComponent(host);
  return get<HostProbeView>(`${BASE}/hosts/probe?host=${q}`);
}
