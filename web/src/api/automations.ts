// 自动化端点（spec 2026-09-11-automation）：规则 CRUD/启停/立即执行/运行历史/cron 预览。
// 类型单源：IDL 生成件（types/api，idl/automation.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  AutomationIDReq,
  AutomationSpecReq,
  AutomationView,
  CronPreviewView,
  CreateAutomationView,
  ListAutomationRunsView,
  ListAutomationsView,
  SetAutomationEnabledReq,
  TriggerAutomationView,
  UpdateAutomationReq,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  AutomationIDReq,
  AutomationRunView,
  AutomationSpecReq,
  AutomationView,
  CronPreviewView,
  CreateAutomationView,
  ListAutomationRunsView,
  ListAutomationsView,
  SetAutomationEnabledReq,
  TriggerAutomationView,
  UpdateAutomationReq,
} from '../types/api';

export function listAutomations(): Promise<ListAutomationsView> {
  return get(`${BASE}/automations`);
}

export function createAutomation(spec: AutomationSpecReq): Promise<CreateAutomationView> {
  return post(`${BASE}/automations/create`, spec);
}

// 部分提交语义（字段空=不改）：UpdateAutomationReq 去 automation_id 后的 Partial 余集。
export function updateAutomation(
  automationId: string,
  spec: Partial<Omit<UpdateAutomationReq, 'automation_id'>>,
): Promise<AutomationView> {
  return post(`${BASE}/automations/update`, { automation_id: automationId, ...spec });
}

export function setAutomationEnabled(automationId: string, enabled: boolean): Promise<AutomationView> {
  const body: SetAutomationEnabledReq = { automation_id: automationId, enabled };
  return post(`${BASE}/automations/enabled`, body);
}

export function deleteAutomation(automationId: string): Promise<void> {
  const body: AutomationIDReq = { automation_id: automationId };
  return post(`${BASE}/automations/delete`, body);
}

export function triggerAutomation(automationId: string): Promise<TriggerAutomationView> {
  const body: AutomationIDReq = { automation_id: automationId };
  return post(`${BASE}/automations/trigger`, body);
}

export function listAutomationRuns(automationId: string, limit = 50, offset = 0): Promise<ListAutomationRunsView> {
  return get(`${BASE}/automations/runs?automation_id=${encodeURIComponent(automationId)}&limit=${limit}&offset=${offset}`);
}

export function previewCron(expr: string): Promise<CronPreviewView> {
  return get(`${BASE}/automations/preview?expr=${encodeURIComponent(expr)}`);
}
