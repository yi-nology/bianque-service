// 资产盘点端点：技能名册 / 注入模式切换 / MCP 清单。
// 类型单源：IDL 生成件（types/api，idl/skill.thrift + idl/mcp.thrift）——本模块只
// re-export + 请求体锚 IDL Req。
import type {
  CreateSkillReq,
  CreateSkillView,
  ListMcpView,
  ListSkillsView,
  SetSkillContentReq,
  SetSkillModeReq,
  SkillContentView,
  SkillDraftView,
  SkillModeView,
} from '../types/api';
import { BASE, get, post } from './client';

// 函数签名未直接消费的 Req 类型也从此 re-export（调用方旧 import 路径不破）。
export type { DistillSessionReq, GetSkillContentReq } from '../types/api';

export type {
  CreateSkillReq,
  CreateSkillView,
  ListMcpView,
  ListSkillsView,
  SetSkillContentReq,
  SetSkillModeReq,
  SkillContentView,
  SkillDraftView,
  SkillModeView,
};

export function listSkills(): Promise<ListSkillsView> {
  return get(`${BASE}/skills`);
}

export function setSkillMode(name: string, mode: string): Promise<SkillModeView> {
  const body: SetSkillModeReq = { name, mode };
  return post(`${BASE}/skills/mode`, body);
}

export function listMcp(): Promise<ListMcpView> {
  return get(`${BASE}/mcp`);
}

export function getSkillContent(name: string): Promise<SkillContentView> {
  return get(`${BASE}/skills/content?name=${encodeURIComponent(name)}`);
}

// MCP server 运行时启停：禁用=派发时工具不可见（Pool 进程不杀）；conf 层禁用不可运行时启用。
export function setMcpEnabled(name: string, enabled: boolean): Promise<{ name: string; enabled: boolean }> {
  return post(`${BASE}/mcp/enabled`, { name, enabled });
}

// 保存技能正文：frontmatter 由平台保留，编辑器只提交正文；保存后自动 reload 热生效。
export function setSkillContent(name: string, body: string): Promise<SkillContentView> {
  const req: SetSkillContentReq = { name, body };
  return post(`${BASE}/skills/content`, req);
}

// 会话提炼草稿（mock 模式返回确定性占位草稿，前端黄条提示）。
export function distillSession(sessionId: string): Promise<SkillDraftView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionId)}/distill`, {});
}

export function createSkill(payload: CreateSkillReq): Promise<CreateSkillView> {
  return post(`${BASE}/skills`, payload);
}
