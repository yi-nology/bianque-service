// 插件总览端点：领域包为中心的组成聚合 + 环境前提满足态（只读；装/卸插件走 experts/ 目录 + 重载）。
import type { ListPluginsResult } from '../types/api';
import { BASE, get } from './client';

export function listPlugins(): Promise<ListPluginsResult> {
  return get(`${BASE}/plugins`);
}
