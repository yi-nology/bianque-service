// 通用 webhook 事件源端点（批次八十四，spec COMPETENCE_UPLIFT_SPEC §3）：源 CRUD
// （admin）+ 最近触发留痕。secret 仅创建/重置响应返回一次。
import { BASE, get, post } from './client';

export interface WebhookFilter {
  path: string;
  op: 'eq' | 'ne' | 'contains' | 'exists' | 'regex';
  value?: string;
}

export interface WebhookSource {
  name: string;
  entry: 'incident' | 'patrol' | 'query' | 'chain';
  expert_slug?: string;
  host?: string;
  cluster?: string;
  filters?: string; // JSON 数组字符串
  template?: string;
  signature_required: boolean;
  rate_per_min: number;
  enabled: boolean;
  secret?: string; // 仅创建/重置响应非空
  team_id?: string; // 团队作用域（批次一百一十二；空=全局）
  created_at?: string;
  updated_at?: string;
}

export interface WebhookSourceInput {
  name: string;
  entry: WebhookSource['entry'];
  expert_slug?: string;
  host?: string;
  cluster?: string;
  filters?: string;
  template?: string;
  signature_required?: boolean;
  rate_per_min?: number;
  enabled?: boolean;
  team_id?: string; // 团队作用域（批次一百一十二；空=全局仅 admin）
}

export interface WebhookEvent {
  id: number;
  source: string;
  status: 'accepted' | 'rejected';
  reason?: string;
  session_id?: string;
  payload?: string;
  created_at: string;
}

export function listWebhookSources(): Promise<{ items: WebhookSource[] }> {
  return get(`${BASE}/webhook-sources`);
}

export function createWebhookSource(input: WebhookSourceInput): Promise<WebhookSource> {
  return post(`${BASE}/webhook-sources`, input);
}

export function updateWebhookSource(name: string, input: Omit<WebhookSourceInput, 'name'>): Promise<WebhookSource> {
  return post(`${BASE}/webhook-sources/${encodeURIComponent(name)}/update`, input);
}

export function deleteWebhookSource(name: string): Promise<void> {
  return post(`${BASE}/webhook-sources/${encodeURIComponent(name)}/delete`, { name });
}

export function resetWebhookSecret(name: string): Promise<{ name: string; secret: string }> {
  return post(`${BASE}/webhook-sources/${encodeURIComponent(name)}/reset-secret`, { name });
}

export function listWebhookEvents(name: string, limit = 50): Promise<{ items: WebhookEvent[] }> {
  return get(`${BASE}/webhook-sources/${encodeURIComponent(name)}/events?limit=${limit}`);
}

// ─── 告警路由规则（批次一百一十二 DB 化管理面）：命中路由的 team_id 决定告警产出
// 会话团队归属；chain 空=纯挂团路由。──

export interface AlertRoute {
  id: number;
  name?: string;
  severity?: string;
  source?: string;
  labels?: string; // JSON map 字符串
  chain?: string; // 空=纯挂团路由
  team_id?: string;
  enabled: boolean;
  origin: string; // conf|user
  created_by?: string;
  created_at?: string;
  updated_at?: string;
}

export interface AlertRouteInput {
  name?: string;
  severity?: string;
  source?: string;
  labels?: string;
  chain?: string;
  team_id?: string;
  enabled?: boolean;
}

export function listAlertRoutes(): Promise<{ items?: AlertRoute[] }> {
  return get(`${BASE}/alert-routes`);
}

export function createAlertRoute(input: AlertRouteInput): Promise<AlertRoute> {
  return post(`${BASE}/alert-routes`, input);
}

export function updateAlertRoute(id: number, input: AlertRouteInput): Promise<AlertRoute> {
  return post(`${BASE}/alert-routes/${id}/update`, input);
}

export function setAlertRouteEnabled(id: number, enabled: boolean): Promise<AlertRoute> {
  return post(`${BASE}/alert-routes/${id}/enabled`, { id, enabled });
}

export function deleteAlertRoute(id: number): Promise<void> {
  return post(`${BASE}/alert-routes/${id}/delete`, { id });
}
