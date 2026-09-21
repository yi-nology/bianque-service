// 设置页端点（spec 2026-09-20-console-settings-page）：多模型档案/角色分配读/写/探测。
import type { GovernanceSettings, LLMProbe, LLMSettings } from '../types/api';
import { BASE, get, post } from './client';

// 单档案提交（api_key 写-only；空=保持该档案现有密封值；revoke_key=吊销密封行）。
export interface UpdateProfilePayload {
  name: string;
  base_url: string;
  api_key_env: string;
  model: string;
  fallback_model: string;
  timeout_seconds: number;
  context_tokens: number;
  max_output_tokens: number;
  api_key: string;
  revoke_key?: boolean;
}

// 多档案全量语义：不在列表中的既有档案=删除（连同其密封密钥）；
// pricing_set 区分「清空定价覆盖」与「未提交」。
export interface UpdateLLMPayload {
  profiles: UpdateProfilePayload[];
  roles: { fast: string; deep: string; judge: string };
  pricing: Record<string, { input_per_m: number; output_per_m: number }>;
  pricing_set: boolean;
}

export function getLLMSettings(): Promise<LLMSettings> {
  return get(`${BASE}/settings/llm`);
}

export function updateLLMSettings(p: UpdateLLMPayload): Promise<{ settings: LLMSettings }> {
  return post(`${BASE}/settings/llm/update`, p);
}

// 探测：未提供的字段回落 fast 角色当前生效值；直打目标端点，不经 mock 桩。
export function testLLMSettings(p: Partial<UpdateProfilePayload>): Promise<LLMProbe> {
  return post(`${BASE}/settings/llm/test`, p);
}

// 治理与通知组：全量表单（数值 0/空串=回落文件基座；开关布尔为全量语义）。
export interface UpdateGovernancePayload {
  session_timeout_minutes: number;
  step_timeout_seconds: number;
  approval_timeout_minutes: number;
  require_separate_approver: boolean;
  fast_track_enabled: boolean;
  fast_track_timeout_minutes: number;
  fast_track_max_risk: number;
  chain_allow_execute: boolean;
  judge_enabled: boolean;
  notify_url: string;
  notify_channel: string;
  notify_base_url: string;
  session_reports: boolean;
}

export function getGovernanceSettings(): Promise<GovernanceSettings> {
  return get(`${BASE}/settings/governance`);
}

export function updateGovernanceSettings(p: UpdateGovernancePayload): Promise<{ settings: GovernanceSettings }> {
  return post(`${BASE}/settings/governance/update`, p);
}
