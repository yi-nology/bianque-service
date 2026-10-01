// 模型策略+用量报表端点（批次八十七，admin 面）。
import { BASE, get, post } from './client';

// 角色→允许档案集（空数组=该角色不限）。
export interface ModelPolicySet {
  fast: string[];
  deep: string[];
  judge: string[];
}

export function getModelPolicies(): Promise<{ policies: ModelPolicySet }> {
  return get(`${BASE}/model-policies`);
}

export function updateModelPolicies(policies: ModelPolicySet): Promise<{ policies: ModelPolicySet }> {
  return post(`${BASE}/model-policies/update`, { policies });
}

export interface UsageDailyRow {
  date: string;
  sessions: number;
  prompt_tokens: number;
  completion_tokens: number;
  cost_usd: number;
}

export interface UsageCreatorRow {
  creator: string;
  sessions: number;
  prompt_tokens: number;
  completion_tokens: number;
  cost_usd: number;
}

export interface UsageModelRow {
  model: string;
  calls: number;
  prompt_tokens: number;
  completion_tokens: number;
}

export interface UsageReport {
  days: number;
  generated_at: string;
  daily: UsageDailyRow[];
  by_creator: UsageCreatorRow[];
  by_model: UsageModelRow[];
}

export function getUsageReport(days = 7): Promise<UsageReport> {
  return get(`${BASE}/overview/usage-report?days=${days}`);
}

// 人读体积（与附件/产物面同口径）。
export function humanSize(n: number): string {
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / 1024 / 1024).toFixed(1)}MB`;
}
