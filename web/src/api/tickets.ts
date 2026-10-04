// 工单双向取单管理面（批次一百零二端点；批次一百一十七补控制台页）：取单源
// CRUD/启停。写面守卫同入口平面（admin 全局/成员本队）。
import { BASE, get, post } from './client';

export interface TicketSource {
  slug: string;
  credential_ref: string;
  jql?: string;
  entry?: string;
  project?: string;
  poll_interval_sec: number;
  enabled: boolean;
  last_poll_at?: string;
  created_by?: string;
  created_at?: string;
  updated_at?: string;
  team_id?: string; // 团队作用域（批次一百一十一；空=全局）
}

export interface TicketSourceInput {
  slug: string;
  credential_ref: string;
  jql?: string;
  entry?: string;
  project?: string;
  poll_interval_sec?: number;
  enabled?: boolean;
  team_id?: string;
}

export function listTicketSources(): Promise<{ items: TicketSource[] }> {
  return get(`${BASE}/ticket-sources`);
}

export function createTicketSource(input: TicketSourceInput): Promise<TicketSource> {
  return post(`${BASE}/ticket-sources`, input);
}

export function updateTicketSource(slug: string, input: Omit<TicketSourceInput, 'slug'>): Promise<TicketSource> {
  return post(`${BASE}/ticket-sources/${encodeURIComponent(slug)}/update`, { slug, ...input });
}

export function setTicketSourceEnabled(slug: string, enabled: boolean): Promise<void> {
  return post(`${BASE}/ticket-sources/${encodeURIComponent(slug)}/enabled`, { slug, enabled });
}

export function deleteTicketSource(slug: string): Promise<void> {
  return post(`${BASE}/ticket-sources/${encodeURIComponent(slug)}/delete`, { slug });
}
