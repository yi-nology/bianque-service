// 会话端点：列表 / 创建 / 详情 / 注入输入。
import type {
  CreateSessionResult,
  InjectInputResult,
  ListSessionsResult,
  SessionDetail,
} from '../types/api';
import { BASE, get, post } from './client';

export function listSessions(): Promise<ListSessionsResult> {
  return get(`${BASE}/sessions`);
}

export function createSession(input: string, host: string, entry = 'incident'): Promise<CreateSessionResult> {
  return post(`${BASE}/sessions`, { entry, input, host });
}

export function getSession(sessionID: string): Promise<SessionDetail> {
  return get(`${BASE}/sessions/${encodeURIComponent(sessionID)}`);
}

export function injectInput(sessionID: string, text: string): Promise<InjectInputResult> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/input`, { text });
}
