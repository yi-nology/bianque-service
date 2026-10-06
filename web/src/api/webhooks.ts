// 通用 webhook 事件源端点（批次八十四，spec COMPETENCE_UPLIFT_SPEC §3）：源 CRUD
// （admin）+ 最近触发留痕。secret 仅创建/重置响应返回一次。
// 告警路由规则（批次一百一十二）同页管理，类型取 alert 域生成件。
// 类型单源：IDL 生成件（types/api，idl/webhook.thrift + idl/alert.thrift）。
import type {
  AlertRouteEnabledReq,
  AlertRouteIDReq,
  AlertRouteList,
  AlertRouteSaveReq,
  AlertRouteUpdateReq,
  AlertRouteView,
  CreateWebhookSourceReq,
  ResetSecretView,
  SourceNameReq,
  UpdateWebhookSourceReq,
  WebhookEventList,
  WebhookSourceList,
  WebhookSourceView,
} from '../types/api';
import { BASE, get, post } from './client';

// 函数签名未直接消费的视图类型也从此 re-export（调用方旧 import 路径不破）。
export type { WebhookEventView, WebhookFilter } from '../types/api';

export type {
  AlertRouteEnabledReq,
  AlertRouteIDReq,
  AlertRouteList,
  AlertRouteSaveReq,
  AlertRouteUpdateReq,
  AlertRouteView,
  CreateWebhookSourceReq,
  ResetSecretView,
  SourceNameReq,
  UpdateWebhookSourceReq,
  WebhookEventList,
  WebhookSourceList,
  WebhookSourceView,
};

export function listWebhookSources(): Promise<WebhookSourceList> {
  return get(`${BASE}/webhook-sources`);
}

export function createWebhookSource(input: CreateWebhookSourceReq): Promise<WebhookSourceView> {
  return post(`${BASE}/webhook-sources`, input);
}

// IDL UpdateWebhookSourceReq 含 name；路径 :name 后端绑定，body 沿用不含 name 的余集（wire 不变）。
export function updateWebhookSource(name: string, input: Omit<UpdateWebhookSourceReq, 'name'>): Promise<WebhookSourceView> {
  return post(`${BASE}/webhook-sources/${encodeURIComponent(name)}/update`, input);
}

export function deleteWebhookSource(name: string): Promise<void> {
  const body: SourceNameReq = { name };
  return post(`${BASE}/webhook-sources/${encodeURIComponent(name)}/delete`, body);
}

export function resetWebhookSecret(name: string): Promise<ResetSecretView> {
  const body: SourceNameReq = { name };
  return post(`${BASE}/webhook-sources/${encodeURIComponent(name)}/reset-secret`, body);
}

export function listWebhookEvents(name: string, limit = 50): Promise<WebhookEventList> {
  return get(`${BASE}/webhook-sources/${encodeURIComponent(name)}/events?limit=${limit}`);
}

// ─── 告警路由规则（批次一百一十二 DB 化管理面）：命中路由的 team_id 决定告警产出
// 会话团队归属；chain 空=纯挂团路由。──

export function listAlertRoutes(): Promise<AlertRouteList> {
  return get(`${BASE}/alert-routes`);
}

export function createAlertRoute(input: AlertRouteSaveReq): Promise<AlertRouteView> {
  return post(`${BASE}/alert-routes`, input);
}

// IDL AlertRouteUpdateReq 含 id；路径 :id 后端绑定，input 沿用不含 id 的余集（wire 不变）。
export function updateAlertRoute(id: number, input: Omit<AlertRouteUpdateReq, 'id'>): Promise<AlertRouteView> {
  return post(`${BASE}/alert-routes/${id}/update`, input);
}

export function setAlertRouteEnabled(id: number, enabled: boolean): Promise<AlertRouteView> {
  const body: AlertRouteEnabledReq = { id, enabled };
  return post(`${BASE}/alert-routes/${id}/enabled`, body);
}

export function deleteAlertRoute(id: number): Promise<void> {
  const body: AlertRouteIDReq = { id };
  return post(`${BASE}/alert-routes/${id}/delete`, body);
}
