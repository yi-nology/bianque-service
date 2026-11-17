// 插件域端点：只读总览（组成聚合）+ 管理面（批次五十三市场运行时；市场镜像浏览随管线退役摘除）。
import type {
  InstallPluginReq,
  ListMarketView,
  ListPluginsView,
  PluginAdminView,
  PluginNameReq,
  PluginOpView,
  SetPluginEnabledReq,
  UpgradePluginReq,
} from '../types/api';
import { BASE, get, post, postForm } from './client';

export function listPlugins(): Promise<ListPluginsView> {
  return get(`${BASE}/plugins`);
}

// ── 管理面（批次五十三）──

export function listPluginAdmin(): Promise<{ plugins: PluginAdminView[] }> {
  return get(`${BASE}/plugins/admin`);
}

// 管理面操作者身份服务端取自 JWT 上下文（operatorOf），请求体不再上报 operator。
//
// expectedFingerprint：**供应链完整性期望值**（批次四百三十八）——非空则服务端逐字
// 比对包内容 pack.yaml 的 sha256，不符即拒（首装无已知哈希时留空 = TOFU 语义不变）。
export function installPlugin(
  path: string,
  expectedFingerprint?: string,
  allowMissingDeps = false,
  allowDestructiveTools = false,
): Promise<PluginOpView> {
  return post(`${BASE}/plugins/install`, {
    path,
    expected_fingerprint: expectedFingerprint,
    allow_missing_deps: allowMissingDeps,
    allow_destructive_tools: allowDestructiveTools,
  } satisfies Partial<InstallPluginReq>);
}

export function upgradePlugin(
  name: string,
  path: string,
  expectedFingerprint?: string,
  allowMissingDeps = false,
  allowDestructiveTools = false,
): Promise<PluginOpView> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/upgrade`, {
    path,
    expected_fingerprint: expectedFingerprint,
    allow_missing_deps: allowMissingDeps,
    allow_destructive_tools: allowDestructiveTools,
  } satisfies Partial<UpgradePluginReq>);
}

export function uninstallPlugin(name: string): Promise<PluginOpView> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/uninstall`, {} satisfies Partial<PluginNameReq>);
}

export function setPluginEnabled(name: string, enabled: boolean): Promise<PluginOpView> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/enable`, { enabled } satisfies Partial<SetPluginEnabledReq>);
}

// rollbackPlugin 回滚到最近一个历史版本（批次四百三十八）：升级/接管后旧版留在
// experts/_trash/，此前无任何入口能装回去 ⇒ 装到坏包只能手工搬目录。
export function rollbackPlugin(name: string): Promise<PluginOpView> {
  return post(`${BASE}/plugins/${encodeURIComponent(name)}/rollback`, {} satisfies Partial<PluginNameReq>);
}

// ── 按值上传通道（批次一百四十 G1）──
// multipart zip 直传：远端/容器部署无同机文件系统时免拷文件；同端点按 Content-Type
// 分流，服务端落 _staging 临时 zip 后复用同一原子安装/升级管线（50MB 上限）。
// allowMissingDeps 强制安装（跳过未满足的环境前提）：multipart 通道没有 JSON body
// ⇒ 走 query 参数（服务端读 query 上的同名键）。
export function installPluginUpload(
  file: File,
  allowMissingDeps = false,
  allowDestructiveTools = false,
): Promise<PluginOpView> {
  const form = new FormData();
  form.append('file', file);
  const q = new URLSearchParams();
  if (allowMissingDeps) q.set('allow_missing_deps', 'true');
  if (allowDestructiveTools) q.set('allow_destructive_tools', 'true');
  const qs = q.toString();
  return postForm(`${BASE}/plugins/install${qs ? `?${qs}` : ''}`, form);
}

export function upgradePluginUpload(
  name: string,
  file: File,
  allowMissingDeps = false,
  allowDestructiveTools = false,
): Promise<PluginOpView> {
  const form = new FormData();
  form.append('file', file);
  const q = new URLSearchParams();
  if (allowMissingDeps) q.set('allow_missing_deps', 'true');
  if (allowDestructiveTools) q.set('allow_destructive_tools', 'true');
  const qs = q.toString();
  return postForm(`${BASE}/plugins/${encodeURIComponent(name)}/upgrade${qs ? `?${qs}` : ''}`, form);
}

// ── 市场浏览与按名安装（批598 A 段，后端 498b2f50）──

// listMarket 市场目录（hub 索引 × 本机登记态合并视图：条目 + hub 来源/索引生成时间）。
export function listMarket(): Promise<ListMarketView> {
  return get(`${BASE}/market/plugins`);
}

// installMarketPlugin 市场按名安装（hub 备 staging → 复用 Install 原子管线）。
// ⚠️ 生成件 MarketInstallReq（498b2f50）仅 name——服务端 consent 通道
//（allow_destructive_tools）未随批落地，MarketInstall 服务面硬编码 false。此处先行
// 上送该键（服务端绑定层对未知键忽略，无害），后端 IDL 补字段后披露重试即闭合，
// 前端无须再改——故不用 satisfies 钉键集（有意超出生成件声明面，理由如上）。
export function installMarketPlugin(name: string, allowDestructiveTools = false): Promise<PluginOpView> {
  return post(`${BASE}/market/plugins/${encodeURIComponent(name)}/install`, {
    name,
    ...(allowDestructiveTools ? { allow_destructive_tools: true } : {}),
  });
}
