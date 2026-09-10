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

// 保存技能正文：frontmatter 由平台保留，编辑器只提交正文；保存后自动 reload 热生效。
export function setSkillContent(name: string, body: string): Promise<SkillContentResult> {
  return post(`${BASE}/skills/content`, { name, body });
}
