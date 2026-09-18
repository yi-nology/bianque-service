// 诊断链模板端点（spec 2026-09-18-chain-v2-workflow §7）：模板 CRUD/启停/手动触发。
// 触发语义：run=entry "chain" 建会话，编排/审批全链与手工会话一致（治理零旁路）。
import type { ChainTemplateView, CreateChainResult, ListChainsResult, RunChainResult } from '../types/api';
import { BASE, get, post } from './client';

export interface ChainSpecInput {
  slug: string;
  name?: string;
  description?: string;
  spec_yaml: string;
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

export type { ChainTemplateView };
