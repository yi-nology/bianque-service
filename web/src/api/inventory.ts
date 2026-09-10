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

export function getSkillContent(name: string): Promise<{ name: string; content: string }> {
  return get(`${BASE}/skills/content?name=${encodeURIComponent(name)}`);
}
