// IM 入站通道平面（批次八十二；批次八十五群聊二态+附件入站；批次一百零四团队作用域）。
// 类型单源：IDL 生成件（types/api，idl/im.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  ImBindingItemView,
  ImChannelEnabledReq,
  ImChannelsView,
  ImChannelSaveReq,
  ImChannelSlugReq,
  ImBindingsView,
  ImChannelTestView,
  LoopbackInjectReq,
  LoopbackOutboxItemView,
  LoopbackOutboxView,
} from '../types/api';
import { BASE, get, post } from './client';

// 函数签名未直接消费的视图类型也从此 re-export（调用方旧 import 路径不破）。
export type { ImChannelStatusView } from '../types/api';

export type {
  ImBindingItemView,
  ImChannelEnabledReq,
  ImChannelsView,
  ImChannelSaveReq,
  ImChannelSlugReq,
  ImBindingsView,
  ImChannelTestView,
  LoopbackInjectReq,
  LoopbackOutboxItemView,
  LoopbackOutboxView,
};

export function listImChannels(): Promise<ImChannelsView> {
  return get(`${BASE}/im/channels`);
}

export function listImBindings(): Promise<ImBindingsView> {
  return get(`${BASE}/im/bindings`);
}

export function loopbackInject(input: LoopbackInjectReq): Promise<void> {
  return post(`${BASE}/im/loopback/inject`, input);
}

export function listLoopbackOutbox(subject = ''): Promise<LoopbackOutboxView> {
  const q = subject ? `?subject=${encodeURIComponent(subject)}` : '';
  return get(`${BASE}/im/loopback/outbox${q}`);
}

// ─── 通道配置 DB 化（批次九十三；写面 admin，写后 Resync 动态生效）───
// IDL 无独立 UpdateImChannelReq：创建/更新共用 ImChannelSaveReq（同形全量语义）。

export function createImChannel(input: ImChannelSaveReq): Promise<void> {
  return post(`${BASE}/im/channels/create`, input);
}

export function updateImChannel(input: ImChannelSaveReq): Promise<void> {
  return post(`${BASE}/im/channels/update`, input);
}

export function deleteImChannel(slug: string): Promise<void> {
  const body: ImChannelSlugReq = { slug };
  return post(`${BASE}/im/channels/delete`, body);
}

export function setImChannelEnabled(slug: string, enabled: boolean): Promise<void> {
  const body: ImChannelEnabledReq = { slug, enabled };
  return post(`${BASE}/im/channels/enabled`, body);
}

export function testImChannel(slug: string): Promise<ImChannelTestView> {
  const body: ImChannelSlugReq = { slug };
  return post(`${BASE}/im/channels/test`, body);
}
