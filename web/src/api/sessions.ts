// 会话端点：列表 / 创建 / 详情 / 注入输入 / 取消。
import type {
  CancelSessionResult,
  CreateSessionResult,
  InjectInputResult,
  ListSessionsResult,
  SessionDetail,
} from '../types/api';
import { BASE, get, post } from './client';

export function listSessions(): Promise<ListSessionsResult> {
  return get(`${BASE}/sessions`);
}

export function createSession(
  input: string,
  host: string,
  entry = 'incident',
  expertSlug?: string,
  policyMode?: string,
): Promise<CreateSessionResult> {
  // expertSlug=显式绑定执行专家（专家粘性会话，出域自动改派）；空省略 = 自动路由。
  // policyMode=执行策略模式（confirm|auto|plan|full）；空省略 = 服务端缺省档。
  return post(`${BASE}/sessions`, {
    entry,
    input,
    host,
    expert_slug: expertSlug || undefined,
    policy_mode: policyMode || undefined,
  });
}

export function getSession(sessionID: string): Promise<SessionDetail> {
  return get(`${BASE}/sessions/${encodeURIComponent(sessionID)}`);
}

export function injectInput(
  sessionID: string,
  text: string,
  opts?: { takeover?: boolean },
): Promise<InjectInputResult> {
  // takeover=接管注入：中断当前轮，立即以本消息开新一轮（缺省=排队续跑）
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/input`, {
    text,
    takeover: opts?.takeover || undefined,
  });
}

export function cancelSession(sessionID: string): Promise<CancelSessionResult> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/cancel`, {});
}
