// 资产盘点端点：技能名册 / 注入模式切换 / MCP 清单。
// 类型单源：IDL 生成件（types/api，idl/skill.thrift + idl/mcp.thrift）——本模块只
// re-export + 请求体锚 IDL Req。
import type {
  CreateSkillReq,
  CreateSkillView,
  DistillSessionReq,
  ListMcpView,
  ListSkillsView,
  McpProbeReq,
  McpProbeView,
  McpToolDetailView,
  SetMcpEnabledReq,
  SetMcpGovernanceReq,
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
  McpProbeReq,
  McpProbeView,
  McpToolDetailView,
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
  return post(`${BASE}/mcp/enabled`, { name, enabled } satisfies Partial<SetMcpEnabledReq>);
}

// MCP 主动探测（批次三百二十四，对标 octop probe 调试闭环）：真实建连 + tools/list，
// 返回连接态/耗时/错误分类/授权 URL + 工具明细（描述/风险级/输入 schema）。
// 服务端 20s 预算（stdio 慢启 server npx 冷缓存实测 10s+）——客户端超时同步放宽 25s。
export function probeMcp(name: string): Promise<McpProbeView> {
  const body = { name } satisfies Partial<McpProbeReq>;
  return post(`${BASE}/mcp/probe`, body, 25_000);
}

// MCP 治理面（批次一百八十七）：包声明 server 激活位/凭证绑定 DB 覆盖——热生效
//（池重建+Resync），无需改 conf 重启。undefined=不改动该轴；clear_credentials=撤绑定
// 覆盖回定义。类型锚 IDL SetMcpGovernanceReq（optional 字段缺省不改动）。
export function setMcpGovernance(
  name: string,
  patch: { activated?: boolean; credentials?: string[]; clear_credentials?: boolean },
): Promise<{ server: string; activated: boolean }> {
  const body: SetMcpGovernanceReq = { server: name, ...patch };
  return post(`${BASE}/mcp/governance`, body);
}

// 保存技能正文：frontmatter 由平台保留，编辑器只提交正文；保存后自动 reload 热生效。
export function setSkillContent(name: string, body: string): Promise<SkillContentView> {
  const req: SetSkillContentReq = { name, body };
  return post(`${BASE}/skills/content`, req);
}

// 会话提炼草稿（mock 模式返回确定性占位草稿，前端黄条提示）。
export function distillSession(sessionId: string): Promise<SkillDraftView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionId)}/distill`, {} satisfies Partial<DistillSessionReq>);
}

export function createSkill(payload: CreateSkillReq): Promise<CreateSkillView> {
  return post(`${BASE}/skills`, payload);
}
