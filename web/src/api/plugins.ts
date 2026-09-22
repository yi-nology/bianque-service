// 插件域端点：只读总览（组成聚合）+ 管理/市场面（批次五十三市场运行时）。
import type {
  ListMarketResult,
  ListPluginsResult,
  PluginAdminView,
  PluginOpResult,
} from '../types/api';
import { BASE, get, operator, post } from './client';

export function listPlugins(): Promise<ListPluginsResult> {
  return get(`${BASE}/plugins`);
}

// ── 管理面（批次五十三）──

export function listPluginAdmin(): Promise<{ plugins: PluginAdminView[] }> {
  return get(`${BASE}/plugins/admin`);
}

export function installPlugin(path: string): Promise<PluginOpResult> {
  return post(`${BASE}/plugins/install`, { path, operator: operator() });
}

export function upgradePlugin(name: string, path: string): Promise<PluginOpResult> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/upgrade`, { path, operator: operator() });
}

export function uninstallPlugin(name: string): Promise<PluginOpResult> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/uninstall`, { operator: operator() });
}

export function setPluginEnabled(name: string, enabled: boolean): Promise<PluginOpResult> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/enable`, { enabled, operator: operator() });
}

export function listMarket(): Promise<ListMarketResult> {
  return get(`${BASE}/market/entries`);
}
