// 设置页端点（spec 2026-09-20-console-settings-page）：多模型档案/角色分配读/写/探测。
// 类型单源：IDL 生成件（types/api，idl/settings.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  GovernanceSettingsView,
  LLMSettingsView,
  TestLLMReq,
  TestLLMView,
  UpdateGovernanceSettingsReq,
  UpdateGovernanceSettingsView,
  UpdateLLMSettingsReq,
  UpdateLLMSettingsView,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  GovernanceSettingsView,
  LLMProfileReq,
  LLMProfileView,
  LLMRolesView,
  LLMSettingsView,
  TestLLMReq,
  TestLLMView,
  UpdateGovernanceSettingsReq,
  UpdateGovernanceSettingsView,
  UpdateLLMSettingsReq,
  UpdateLLMSettingsView,
} from '../types/api';

export function getLLMSettings(): Promise<LLMSettingsView> {
  return get(`${BASE}/settings/llm`);
}

// 多档案全量语义：不在列表中的既有档案=删除（连同其密封密钥）；
// pricing_set 区分「清空定价覆盖」与「未提交」。
export function updateLLMSettings(p: UpdateLLMSettingsReq): Promise<UpdateLLMSettingsView> {
  return post(`${BASE}/settings/llm/update`, p);
}

// 探测：未提供的字段回落 fast 角色当前生效值；直打目标端点，不经 mock 桩。
export function testLLMSettings(p: TestLLMReq): Promise<TestLLMView> {
  return post(`${BASE}/settings/llm/test`, p);
}

// 治理与通知组：全量表单（数值 0/空串=回落文件基座；开关布尔为全量语义）。
export function getGovernanceSettings(): Promise<GovernanceSettingsView> {
  return get(`${BASE}/settings/governance`);
}

export function updateGovernanceSettings(p: UpdateGovernanceSettingsReq): Promise<UpdateGovernanceSettingsView> {
  return post(`${BASE}/settings/governance/update`, p);
}
