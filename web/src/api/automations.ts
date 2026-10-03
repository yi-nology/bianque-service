// 自动化端点（spec 2026-09-11-automation）：规则 CRUD/启停/立即执行/运行历史/cron 预览。
import type {
  AutomationRunView,
  AutomationView,
  CronPreviewResult,
  CreateAutomationResult,
  ListAutomationRunsResult,
  ListAutomationsResult,
  TriggerAutomationResult,
} from '../types/api';
import { BASE, get, post } from './client';

export interface AutomationSpec {
  title: string;
  trigger_type: string;
  cron_expr?: string;
  run_at?: string;
  entry?: string;
  input: string;
  host?: string;
  cluster?: string; // K8s 集群目标（=kubeconfig 凭证名）；非空时 host 置空（二态互斥）
  expert_slug?: string; // 绑定执行专家；空=自动路由
  overlap?: string;
  max_runs?: number;
  policy_mode?: string; // 到点会话执行策略模式（confirm|auto|plan|full）；空=服务端缺省档
  team_id?: string; // 团队作用域（批次一百零六；空=全局仅 admin，非空=成员可管本队、产出落团）
}

export function listAutomations(): Promise<ListAutomationsResult> {
  return get(`${BASE}/automations`);
}

export function createAutomation(spec: AutomationSpec): Promise<CreateAutomationResult> {
  return post(`${BASE}/automations/create`, spec);
}

export function updateAutomation(automationId: string, spec: Partial<AutomationSpec>): Promise<AutomationView> {
  return post(`${BASE}/automations/update`, { automation_id: automationId, ...spec });
}

export function setAutomationEnabled(automationId: string, enabled: boolean): Promise<AutomationView> {
  return post(`${BASE}/automations/enabled`, { automation_id: automationId, enabled });
}

export function deleteAutomation(automationId: string): Promise<void> {
  return post(`${BASE}/automations/delete`, { automation_id: automationId });
}

export function triggerAutomation(automationId: string): Promise<TriggerAutomationResult> {
  return post(`${BASE}/automations/trigger`, { automation_id: automationId });
}

export function listAutomationRuns(automationId: string, limit = 50, offset = 0): Promise<ListAutomationRunsResult> {
  return get(`${BASE}/automations/runs?automation_id=${encodeURIComponent(automationId)}&limit=${limit}&offset=${offset}`);
}

export function previewCron(expr: string): Promise<CronPreviewResult> {
  return get(`${BASE}/automations/preview?expr=${encodeURIComponent(expr)}`);
}

export type { AutomationRunView, AutomationView };
