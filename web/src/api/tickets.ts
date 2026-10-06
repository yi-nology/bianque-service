// 工单双向取单管理面（批次一百零二端点；批次一百一十七补控制台页）：取单源
// CRUD/启停。写面守卫同入口平面（admin 全局/成员本队）。
// 类型单源：IDL 生成件（types/api，idl/ticket.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  TicketEnabledReq,
  TicketSlugReq,
  TicketSourceList,
  TicketSourceSaveReq,
  TicketSourceUpdateReq,
  TicketSourceView,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  TicketEnabledReq,
  TicketSlugReq,
  TicketSourceList,
  TicketSourceSaveReq,
  TicketSourceUpdateReq,
  TicketSourceView,
};

export function listTicketSources(): Promise<TicketSourceList> {
  return get(`${BASE}/ticket-sources`);
}

export function createTicketSource(input: TicketSourceSaveReq): Promise<TicketSourceView> {
  return post(`${BASE}/ticket-sources`, input);
}

// IDL TicketSourceUpdateReq 含 slug；路径 :slug 后端绑定，body 沿用不含 slug 的余集（wire 不变）。
export function updateTicketSource(slug: string, input: Omit<TicketSourceUpdateReq, 'slug'>): Promise<TicketSourceView> {
  const body: TicketSourceUpdateReq = { slug, ...input };
  return post(`${BASE}/ticket-sources/${encodeURIComponent(slug)}/update`, body);
}

export function setTicketSourceEnabled(slug: string, enabled: boolean): Promise<void> {
  const body: TicketEnabledReq = { slug, enabled };
  return post(`${BASE}/ticket-sources/${encodeURIComponent(slug)}/enabled`, body);
}

export function deleteTicketSource(slug: string): Promise<void> {
  const body: TicketSlugReq = { slug };
  return post(`${BASE}/ticket-sources/${encodeURIComponent(slug)}/delete`, body);
}
