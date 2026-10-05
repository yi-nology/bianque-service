import type { CredentialRequirementView } from './credentials';
import type { McpDepView } from './mcp';

// ── 插件总览（插件化可视化页；与 idl/bianque.thrift 一一对应）──
export interface PluginView {
  name: string;
  dir: string;
  version?: string;
  description?: string;
  api_version: number;
  experts: string[];
  skills: string[];
  chains?: string[]; // 包声明链 slug（门面第四资产）
  mcp_manifests: string[];
  credential_types: string[];
  requires_credentials: CredentialRequirementView[];
  depends_skills: string[];
  depends_mcp: McpDepView[];
  provides_skills: string[];
  provides_experts: string[];
  changelog?: string;
}

export interface ListPluginsResult {
  plugins: PluginView[];
}

// ── 插件管理面（批次五十三市场运行时；与 idl/plugin.thrift 对应）──

export interface PluginAdminView {
  name: string;
  source: 'core' | 'market';
  origin?: string;
  version?: string;
  description?: string;
  disabled: boolean;
  experts?: string[];
  fingerprint?: string;
  installed_at?: string;
  dir_present: boolean;
  // 专家级迷你包血缘（bq-markettool install --expert 产物；2026-10-05 批）。
  derived_from?: { pack: string; version: string; expert: string };
  // 源包在位版本 ≠ 派生时版本（源包升级后未重派生）；undefined=源包不在位无法判定。
  derived_stale?: boolean;
}

export interface ListPluginAdminResult {
  plugins: PluginAdminView[];
}

export interface PluginOpResult {
  ok: boolean;
  name: string;
  plugin?: PluginAdminView;
}
