// 诊断链模板端点（spec 2026-09-18-chain-v2-workflow §7）：模板 CRUD/启停/手动触发。
// 触发语义：run=entry "chain" 建会话，编排/审批全链与手工会话一致（治理零旁路）。
import type { ChainAlertRoutesResult, ChainDefGetResult, ChainNodeProbeResult, ChainRunsResult, ChainTemplateView, ChainValidateResult, CreateChainResult, ListChainsResult, RunChainResult } from '../types/api';
import { BASE, get, post } from './client';

export interface ChainSpecInput {
  slug: string;
  name?: string;
  description?: string;
  spec_yaml: string;
  team_id?: string; // 团队作用域（批次一百一十六；空=全局仅 admin，非空=本队链）
}

export function listChains(): Promise<ListChainsResult> {
  return get(`${BASE}/chains`);
}

export function createChain(spec: ChainSpecInput): Promise<CreateChainResult> {
  return post(`${BASE}/chains/create`, spec);
}

export function getChain(chainId: string): Promise<ChainTemplateView> {
  return get(`${BASE}/chains/get?chain_id=${encodeURIComponent(chainId)}`);
}

export function updateChain(chainId: string, spec: Partial<ChainSpecInput>): Promise<ChainTemplateView> {
  return post(`${BASE}/chains/update`, { chain_id: chainId, ...spec });
}

export function setChainEnabled(chainId: string, enabled: boolean): Promise<ChainTemplateView> {
  return post(`${BASE}/chains/enabled`, { chain_id: chainId, enabled });
}

export function deleteChain(chainId: string): Promise<void> {
  return post(`${BASE}/chains/delete`, { chain_id: chainId });
}

export function runChain(chainId: string, input: string, host?: string): Promise<RunChainResult> {
  return post(`${BASE}/chains/run`, { chain_id: chainId, input, host: host ?? '' });
}

// 链运行历史（entry=chain 会话，新→旧；slug=pinned_expert 查询键）。
export function getChainRuns(slug: string, limit = 20): Promise<ChainRunsResult> {
  return get(`${BASE}/chains/runs?slug=${encodeURIComponent(slug)}&limit=${limit}`);
}

// 保存前校验+结构回显（不落库）：复用服务端全量校验清单，通过则返回只读缩进结构。
export function validateChain(slug: string, spec_yaml: string): Promise<ChainValidateResult> {
  return post(`${BASE}/chains/validate`, { slug, spec_yaml });
}

// 包声明链 def 只读面（运行时拓扑按 slug 寻结构；slug 不在包链集合 → spec_yaml 空串）。
export function getChainDef(slug: string): Promise<ChainDefGetResult> {
  return get(`${BASE}/chains/def?slug=${encodeURIComponent(slug)}`);
}

// 告警→链路由规则只读清单（含链可用性校验；规则由服务端 conf 配置，改后重启生效）。
export function getChainAlertRoutes(): Promise<ChainAlertRoutesResult> {
  return get(`${BASE}/chains/routes`);
}

export type { ChainTemplateView, ChainValidateResult, ChainDefGetResult };

// 工具节点试调（单节点 dry-run）：只读直调一次；变异工具被审计门拦成待批文案。
export function probeChainNode(tool: string, argsJson: string, host?: string): Promise<ChainNodeProbeResult> {
  return post(`${BASE}/chains/node-probe`, { tool, args_json: argsJson, host: host ?? '' });
}
