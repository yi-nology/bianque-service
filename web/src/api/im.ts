// IM 入站通道平面（批次八十二；批次八十五群聊二态+附件入站）。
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
  bind_key: string; // p2p: <channel>:<subject>:p2p；群: <channel>:group:<chat_id>[:<sender>]
  session_id: string;
  creator: string; // im:<kind>
  updated_at: string;
  chat_id?: string; // 群锚点（p2p 空）
  sender_id?: string; // member 档成员锚点
  routing_mode?: '' | 'shared' | 'member';
}

export interface LoopbackOutboxItem {
  subject: string;
  chat_type: string;
  text: string;
  at: string;
}

export interface LoopbackInjectInput {
  subject: string; // group 时=群 id
  text: string;
  chat_type?: 'p2p' | 'group';
  sender?: string;
  attachment_names?: string[];
}

export function listImChannels(): Promise<{ items: ImChannelStatus[] }> {
  return get(`${BASE}/im/channels`);
}

export function listImBindings(): Promise<{ items: ImBindingItem[] }> {
  return get(`${BASE}/im/bindings`);
}

export function loopbackInject(input: LoopbackInjectInput): Promise<void> {
  return post(`${BASE}/im/loopback/inject`, input);
}

export function listLoopbackOutbox(subject = ''): Promise<{ items: LoopbackOutboxItem[] }> {
  const q = subject ? `?subject=${encodeURIComponent(subject)}` : '';
  return get(`${BASE}/im/loopback/outbox${q}`);
}
