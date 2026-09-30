// IM 入站通道平面（批次八十二）：通道状态/会话绑定/回环注入与回执。
import { BASE, get, post } from './client';

export interface ImChannelStatus {
  id: string;
  kind: string; // loopback|lark|...
  running: boolean;
  entry: string;
  host: string;
  expert: string;
}

export interface ImBindingItem {
  id: number;
  bind_key: string; // <channel>:<subject>:<chat_type>
  session_id: string;
  creator: string; // im:<kind>
  updated_at: string;
}

export interface LoopbackOutboxItem {
  subject: string;
  chat_type: string;
  text: string;
  at: string;
}

export function listImChannels(): Promise<{ items: ImChannelStatus[] }> {
  return get(`${BASE}/im/channels`);
}

export function listImBindings(): Promise<{ items: ImBindingItem[] }> {
  return get(`${BASE}/im/bindings`);
}

export function loopbackInject(subject: string, text: string): Promise<void> {
  return post(`${BASE}/im/loopback/inject`, { subject, text });
}

export function listLoopbackOutbox(subject = ''): Promise<{ items: LoopbackOutboxItem[] }> {
  const q = subject ? `?subject=${encodeURIComponent(subject)}` : '';
  return get(`${BASE}/im/loopback/outbox${q}`);
}
