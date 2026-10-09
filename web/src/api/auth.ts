// 身份面端点（spec 2026-09-21-identity-isolation-accesslog）：登录/注册/当前身份/
// 改密/邀请码管理/访问日志查询。token 落 localStorage 与手动 JWT 同通道（client.token）。
// 类型单源：IDL 生成件（types/api，idl/auth.thrift + idl/accesslog.thrift）。
import type {
  ListUsersView,
  AccessLogListView,
  ChangePasswordReq,
  CreateInviteReq,
  InviteCodeView,
  InviteListView,
  ListAccessLogsReq,
  LoginReq,
  LoginResultView,
  MeView,
  OidcStatusView,
  RegisterReq,
  RevokeInviteReq,
} from '../types/api';
import { BASE, get, post } from './client';

// 函数签名未直接消费的视图类型也从此 re-export（调用方旧 import 路径不破）。
export type { AccessLogItemView } from '../types/api';

export type {
  AccessLogListView,
  ChangePasswordReq,
  CreateInviteReq,
  InviteCodeView,
  InviteListView,
  ListAccessLogsReq,
  LoginReq,
  LoginResultView,
  MeView,
  OidcStatusView,
  RegisterReq,
  RevokeInviteReq,
};

// clientId 参数在调用方显式传（登录/注册成功即收编匿名期会话）。
export function login(username: string, password: string, clientId: string): Promise<LoginResultView> {
  const body: LoginReq = { username, password, client_id: clientId };
  return post(`${BASE}/auth/login`, body);
}

export function register(username: string, password: string, inviteCode: string, clientId: string): Promise<LoginResultView> {
  const body: RegisterReq = { username, password, invite_code: inviteCode, client_id: clientId };
  return post(`${BASE}/auth/register`, body);
}

export function me(): Promise<MeView> {
  return get(`${BASE}/auth/me`);
}

export function changePassword(oldPassword: string, newPassword: string): Promise<void> {
  const body: ChangePasswordReq = { old_password: oldPassword, new_password: newPassword };
  return post(`${BASE}/auth/password`, body);
}

export function createInvite(): Promise<InviteCodeView> {
  const body: CreateInviteReq = { placeholder: '' };
  return post(`${BASE}/invites`, body);
}

// 用户名册（批次二百四十九：团队加成员选择器数据源；admin 面，停用账号不回）
export function listUsers(): Promise<ListUsersView> {
  return get(`${BASE}/users`);
}

export function listInvites(): Promise<InviteListView> {
  return get(`${BASE}/invites`);
}

export function revokeInvite(code: string): Promise<void> {
  const body: RevokeInviteReq = { code };
  return post(`${BASE}/invites/revoke`, body);
}

// IDL ListAccessLogsReq 全键必填（wire 空串=不过滤）；前端收窄为 Partial，空值不进 query。
export function listAccessLogs(params: Partial<ListAccessLogsReq>): Promise<AccessLogListView> {
  const q = new URLSearchParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== '') q.set(k, String(v));
  });
  return get(`${BASE}/access-logs?${q.toString()}`);
}

// OIDC SSO（批次九十二）：enabled 供登录页渲染入口判据；发起走全页 302（非 fetch）。
export function oidcStatus(): Promise<OidcStatusView> {
  return get(`${BASE}/auth/oidc/status`);
}
