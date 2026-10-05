// IM 入站通道平面（批次八十二；批次八十五群聊二态+附件入站；批次一百零四团队作用域）。
import { BASE, get, post } from './client';

export interface ImChannelStatus {
  id: string;
  kind: string; // loopback|lark|...
  running: boolean;
  entry: string;
  host: string;
  expert: string;
  // 批次九十三 DB 化扩展
  enabled: boolean;
  group_routing?: string; // shared(空)|member
  credential_ref?: string;
  source?: string; // conf|user|（fixed 空）
  error?: string; // 最近启动失败原因（空=无）
  fixed: boolean; // 回环等常驻调试件（只读）
  team_id?: string; // 团队作用域（批次一百零四；空=全局）
}

export interface ImChannelSaveInput {
  slug: string;
  kind: string; // lark/dingtalk/wecom/qq（后端 channelKindRegistry 单源；loopback 为内置调试件不入库）
  enabled: boolean;
  expert?: string;
  entry?: string;
  host?: string;
  group_routing?: string;
  credential_ref: string;
  team_id?: string; // 团队作用域（批次一百零四；空=全局，仅 admin 可建）
}

export interface ImChannelTestResult {
  ok: boolean;
  detail: string;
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

// ─── 通道配置 DB 化（批次九十三；写面 admin，写后 Resync 动态生效）───

export function createImChannel(input: ImChannelSaveInput): Promise<void> {
  return post(`${BASE}/im/channels/create`, input);
}

export function updateImChannel(input: ImChannelSaveInput): Promise<void> {
  return post(`${BASE}/im/channels/update`, input);
}

export function deleteImChannel(slug: string): Promise<void> {
  return post(`${BASE}/im/channels/delete`, { slug });
}

export function setImChannelEnabled(slug: string, enabled: boolean): Promise<void> {
  return post(`${BASE}/im/channels/enabled`, { slug, enabled });
}

export function testImChannel(slug: string): Promise<ImChannelTestResult> {
  return post(`${BASE}/im/channels/test`, { slug });
}
