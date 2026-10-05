// 插件域端点：只读总览（组成聚合）+ 管理面（批次五十三市场运行时；市场镜像浏览随管线退役摘除）。
import type {
  ListPluginsResult,
  PluginAdminView,
  PluginOpResult,
} from '../types/api';
import { BASE, get, post, postForm } from './client';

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

// ── 按值上传通道（批次一百四十 G1）──
// multipart zip 直传：远端/容器部署无同机文件系统时免拷文件；同端点按 Content-Type
// 分流，服务端落 _staging 临时 zip 后复用同一原子安装/升级管线（50MB 上限）。
export function installPluginUpload(file: File): Promise<PluginOpResult> {
  const form = new FormData();
  form.append('file', file);
  return postForm(`${BASE}/plugins/install`, form);
}

export function upgradePluginUpload(name: string, file: File): Promise<PluginOpResult> {
  const form = new FormData();
  form.append('file', file);
  return postForm(`${BASE}/plugins/${encodeURIComponent(name)}/upgrade`, form);
}
