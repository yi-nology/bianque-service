// 身份面端点（spec 2026-09-21-identity-isolation-accesslog）：登录/注册/当前身份/
// 改密/邀请码管理/访问日志查询。token 落 localStorage 与手动 JWT 同通道（client.token）。
import { BASE, get, post } from './client';

export interface LoginResult {
  token: string;
  username: string;
  role: 'admin' | 'user';
  default_password: boolean;
}

export interface MeInfo {
  identity: string;
  role: 'admin' | 'user' | 'anonymous';
  anonymous: boolean;
  remaining: number; // 匿名今日剩余提问数；非匿名 -1=不限
}

export interface InviteCode {
  code: string;
  created_by: string;
  used_by: string;
  used_at: string;
  revoked_at: string;
  created_at: string;
}

export interface AccessLogItem {
  id: number;
  ts: string;
  ip: string;
  remote_ip: string;
  identity: string;
  role: string;
  method: string;
  path: string;
  session_id: string;
  status: number;
  latency_ms: number;
  user_agent: string;
}

// clientId 参数在调用方显式传（登录/注册成功即收编匿名期会话）。
export function login(username: string, password: string, clientId: string): Promise<LoginResult> {
  return post(`${BASE}/auth/login`, { username, password, client_id: clientId });
}

export function register(username: string, password: string, inviteCode: string, clientId: string): Promise<LoginResult> {
  return post(`${BASE}/auth/register`, { username, password, invite_code: inviteCode, client_id: clientId });
}

export function me(): Promise<MeInfo> {
  return get(`${BASE}/auth/me`);
}

export function changePassword(oldPassword: string, newPassword: string): Promise<void> {
  return post(`${BASE}/auth/password`, { old_password: oldPassword, new_password: newPassword });
}

export function createInvite(): Promise<InviteCode> {
  return post(`${BASE}/invites`, { placeholder: '' });
}

export function listInvites(): Promise<{ items: InviteCode[] }> {
  return get(`${BASE}/invites`);
}

export function revokeInvite(code: string): Promise<void> {
  return post(`${BASE}/invites/revoke`, { code });
}

export function listAccessLogs(params: { identity?: string; ip?: string; path_prefix?: string; limit?: number; offset?: number }): Promise<{ items: AccessLogItem[] }> {
  const q = new URLSearchParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== '') q.set(k, String(v));
  });
  return get(`${BASE}/access-logs?${q.toString()}`);
}

// OIDC SSO（批次九十二）：enabled 供登录页渲染入口判据；发起走全页 302（非 fetch）。
export function oidcStatus(): Promise<{ enabled: boolean }> {
  return get(`${BASE}/auth/oidc/status`);
}
