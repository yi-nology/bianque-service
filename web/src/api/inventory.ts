// 资产盘点端点：技能名册 / 注入模式切换 / MCP 清单。
import type { ListMcpResult, ListSkillsResult, SkillModeResult } from '../types/api';
import { BASE, get, post } from './client';

export function listSkills(): Promise<ListSkillsResult> {
  return get(`${BASE}/skills`);
}

export function setSkillMode(name: string, mode: string): Promise<SkillModeResult> {
  return post(`${BASE}/skills/mode`, { name, mode });
}

export function listMcp(): Promise<ListMcpResult> {
  return get(`${BASE}/mcp`);
}

export interface SkillContentResult {
  name: string;
  description: string;
  mode: string;
  body: string;
}

export function getSkillContent(name: string): Promise<SkillContentResult> {
  return get(`${BASE}/skills/content?name=${encodeURIComponent(name)}`);
}

// MCP server 运行时启停：禁用=派发时工具不可见（Pool 进程不杀）；conf 层禁用不可运行时启用。
export function setMcpEnabled(name: string, enabled: boolean): Promise<{ name: string; enabled: boolean }> {
  return post(`${BASE}/mcp/enabled`, { name, enabled });
}

// 保存技能正文：frontmatter 由平台保留，编辑器只提交正文；保存后自动 reload 热生效。
export function setSkillContent(name: string, body: string): Promise<SkillContentResult> {
  return post(`${BASE}/skills/content`, { name, body });
}

// 会话提炼草稿（mock 模式返回确定性占位草稿，前端黄条提示）。
export interface SkillDraftResult {
  name: string;
  description: string;
  pack: string;
  content: string;
  mock: boolean;
}

export function distillSession(sessionId: string): Promise<SkillDraftResult> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionId)}/distill`, {});
}

export interface CreateSkillPayload {
  pack: string;
  name: string;
  description: string;
  content: string;
}

export function createSkill(payload: CreateSkillPayload): Promise<{ name: string; path: string }> {
  return post(`${BASE}/skills`, payload);
}
