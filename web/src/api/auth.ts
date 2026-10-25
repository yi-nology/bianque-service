// 身份面端点（spec 2026-09-21-identity-isolation-accesslog）：登录/注册/当前身份/
// 改密/邀请码管理/访问日志查询。token 落 localStorage 与手动 JWT 同通道（client.token）。
// 类型单源：IDL 生成件（types/api，idl/auth.thrift + idl/accesslog.thrift）。
import type {
  AccessLogListView,
  ChangePasswordReq,
  ChangePasswordView,
  CreateInviteReq,
  InviteCodeView,
  InviteListView,
  ListAccessLogsReq,
  ListUsersView,
  LoginReq,
  LoginResultView,
  MeView,
  OidcStatusView,
  RegisterReq,
  RevokeInviteReq,
  SetUserEnabledReq,
  SetUserEnabledView,
  SetUserRoleReq,
  SetUserRoleView,
  UserDataEraseReq,
  UserDataEraseView,
  UserDataExportView,
} from '../types/api';
import { BASE, get, post } from './client';

// 函数签名未直接消费的视图类型也从此 re-export（调用方旧 import 路径不破）。
export type { AccessLogItemView } from '../types/api';

export type {
  AccessLogListView,
  ChangePasswordReq,
  ChangePasswordView,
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

// changePassword 改密；返回**续发 token**（批次四百四十四）——服务端在改密时递增令牌
// 代次（⇒ 所有存量登录态作废，含本机那一枚）⇒ 必须用新 token 续上，否则改完即登出。
export function changePassword(oldPassword: string, newPassword: string): Promise<ChangePasswordView> {
  const body: ChangePasswordReq = { old_password: oldPassword, new_password: newPassword };
  return post(`${BASE}/auth/password`, body);
}

export function createInvite(): Promise<InviteCodeView> {
  const body: CreateInviteReq = { placeholder: '' };
  return post(`${BASE}/invites`, body);
}

// 用户名册（批次二百四十九：团队加成员选择器数据源；admin 面）。
//
// ⚠️ **分面**（批次四百三十八）：includeDisabled=true ⇒ 含停用账号（账号生命周期
// 管理台：看得见才能恢复）；缺省 ⇒ 只回未停用账号（成员选择器语义不变——不能把
// 停用账号列进候选）。同一端点服务两个需求相反的消费面 ⇒ 显式开关分面。
// listUsers 用户名册（**服务端分页 + 关键字过滤**，批次四百四十二）。
//
// includeDisabled：含停用账号（管理台要看得见才能恢复；成员选择器不要）。
// keyword/page/pageSize：分页与过滤（缺省=首页、每页 50；上限 200）。
export function listUsers(
  includeDisabled = false,
  keyword = '',
  page = 0,
  pageSize = 0,
): Promise<ListUsersView> {
  const q = new URLSearchParams();
  if (includeDisabled) q.set('include_disabled', 'true');
  if (keyword) q.set('keyword', keyword);
  if (page > 0) q.set('page', String(page));
  if (pageSize > 0) q.set('page_size', String(pageSize));
  const qs = q.toString();
  return get(`${BASE}/users${qs ? `?${qs}` : ''}`);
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

// ── 全局角色变更 + 数据主体权利面（批次二百七十一，消费批267/268 端点）──

// setUserRole 全局角色变更（admin-only；守卫链在服务层：词表/不可改自己/最后一个
// admin 不可降级）。生效时点=目标用户下次签发 token（批267 语义）。
export function setUserRole(username: string, role: string): Promise<SetUserRoleView> {
  return post(`${BASE}/users/${encodeURIComponent(username)}/role`, { role } satisfies Partial<SetUserRoleReq>);
}

// setUserEnabled 账号启停（admin-only；批次四百三十八）：enabled=false=停用
// （**存量 token 即刻作废**，不等 JWT TTL）；true=恢复启用。守卫链在服务层
// （不可停用自己 / 最后一个 admin 不可停用）。
export function setUserEnabled(username: string, enabled: boolean): Promise<SetUserEnabledView> {
  return post(`${BASE}/users/${encodeURIComponent(username)}/enabled`, { enabled } satisfies Partial<SetUserEnabledReq>);
}

// exportUserData 数据主体导出（admin 或本人）：bundle=全量个人数据 JSON 字符串。
export function exportUserData(username: string): Promise<UserDataExportView> {
  return get(`${BASE}/users/${encodeURIComponent(username)}/export`);
}

// eraseUserData 数据主体删除（admin-only）：级联硬删+user 行匿名化保留；
// 豁免面（audit/approval）不删——语义单源 repo/repo_userdata.go 头注。
export function eraseUserData(username: string): Promise<UserDataEraseView> {
  return post(`${BASE}/users/${encodeURIComponent(username)}/erase`, { username } satisfies Partial<UserDataEraseReq>);
}
