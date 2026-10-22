// 自动化端点（spec 2026-09-11-automation）：规则 CRUD/启停/立即执行/运行历史/cron 预览。
// 类型单源：IDL 生成件（types/api，idl/automation.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  AutomationIDReq,
  AutomationNlDraftReq,
  AutomationNlDraftView,
  AutomationSpecReq,
  AutomationView,
  CreateAutomationView,
  CronPreviewView,
  ListAutomationRunsView,
  ListAutomationsView,
  SetAutomationEnabledReq,
  TriggerAutomationView,
  UpdateAutomationReq,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  AutomationIDReq,
  AutomationNlDraftView,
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
  return post(`${BASE}/automations/update`, { automation_id: automationId, ...spec } satisfies Partial<UpdateAutomationReq>);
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

// 运行历史分页。批次一百七十四：automationId 空缺省=全局簿记模式（服务端按可见规则集
// 过滤——团队作用域在服务端裁定），定时触发 skipped/failed 在统一运行面显形。
export function listAutomationRuns(automationId = '', limit = 50, offset = 0): Promise<ListAutomationRunsView> {
  const q = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  if (automationId) q.set('automation_id', automationId);
  return get(`${BASE}/automations/runs?${q.toString()}`);
}

// 自然语言创建草稿（批次一百七十九）：LLM 抽取不落库——回填新建抽屉人工确认。
// LLM 实测可超 10s 全站缺省超时（批次一百八十二实弹 499 在案），宽限 120s 同 chains 侧。
export function nlDraftAutomation(text: string): Promise<AutomationNlDraftView> {
  return post(`${BASE}/automations/nl-draft`, { text } satisfies Partial<AutomationNlDraftReq>, 120_000);
}

export function previewCron(expr: string): Promise<CronPreviewView> {
  return get(`${BASE}/automations/preview?expr=${encodeURIComponent(expr)}`);
}
