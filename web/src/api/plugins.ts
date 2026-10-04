// 插件域端点：只读总览（组成聚合）+ 管理面（批次五十三市场运行时；市场镜像浏览随管线退役摘除）。
import type {
  ListPluginsResult,
  PluginAdminView,
  PluginOpResult,
} from '../types/api';
import { BASE, get, post } from './client';

export function listPlugins(): Promise<ListPluginsResult> {
  return get(`${BASE}/plugins`);
}

// ── 管理面（批次五十三）──

export function listPluginAdmin(): Promise<{ plugins: PluginAdminView[] }> {
  return get(`${BASE}/plugins/admin`);
}

// 管理面操作者身份服务端取自 JWT 上下文（operatorOf），请求体不再上报 operator。
export function installPlugin(path: string): Promise<PluginOpResult> {
  return post(`${BASE}/plugins/install`, { path });
}

export function upgradePlugin(name: string, path: string): Promise<PluginOpResult> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/upgrade`, { path });
}

export function uninstallPlugin(name: string): Promise<PluginOpResult> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/uninstall`, {});
}

export function setPluginEnabled(name: string, enabled: boolean): Promise<PluginOpResult> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/enable`, { enabled });
}
